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

import { Box, Link, Sidebar, Tooltip, Typography } from "@wso2/oxygen-ui";
import { useCallback, useEffect, useMemo, type JSX } from "react";
import { Link as NavigateLink, useLocation } from "react-router";
import {
  type CsmNavNode,
  type CsmNavSection,
  navNodeById,
  navNodeHref,
  navNodeMatchForPath,
  navSectionForPath,
} from "@config/csmNavItems";
import {
  featureState,
  hasVisibleShortcutChild,
  isPreviewedOnly,
  visibleNavChildren,
  visibleNavSections,
  visibleRailChildren,
  visibleShortcutTo,
} from "@config/featureFlags";
import { companyName } from "@config/appearanceConfig";
import { useFeaturePreviewOverrides } from "@config/featurePreview";
import type { PortalAccess } from "@context/current-user/portalAccess";
import { usePortalAccess, useSafeCurrentUserId } from "@context/current-user/usePortalAccess";
import { useNavTransition } from "@hooks/useNavTransition";

/** Tooltip for a disabled WIP item. Includes the label so the collapsed rail
 *  (which hides the label) still says which feature it is. */
const wipTooltip = (label: string): string =>
  `${label} — this section is still under construction`;

const TERMS_OF_SERVICE_URL = "https://choreolabs.com/terms-of-use/";
const PRIVACY_POLICY_URL = "https://choreolabs.com/privacy-policy";

// Persists the last resolved section across a full page reload, and is the
// single home for it — no in-component ref/state mirror, so nothing is read
// out of a ref during render (react-hooks/refs). sessionStorage (not
// localStorage) because this is transient nav context for the current tab,
// not a durable preference like SIDEBAR_COLLAPSED_KEY.
const LAST_SECTION_KEY = "csm.sidebar.lastSection";

function getLastSectionId(): string {
  try {
    const stored = sessionStorage.getItem(LAST_SECTION_KEY);
    if (!stored) return "dashboard";
    // Normalise on read, not just on write. The fallback must be a *section*
    // id, and an earlier build persisted a submenu child's dotted id verbatim
    // (`operations.incidents`) -- sessionStorage survives a reload, so a tab
    // that was open across that deploy can still hand one back. Reading
    // defensively keeps the very first render correct no matter what wrote it.
    const dot = stored.indexOf(".");
    return dot === -1 ? stored : stored.slice(0, dot);
  } catch {
    return "dashboard";
  }
}

function setLastSectionId(id: string): void {
  try {
    sessionStorage.setItem(LAST_SECTION_KEY, id);
  } catch {
    /* ignore */
  }
}

interface CsmSideBarProps {
  collapsed: boolean;
  expandedMenus?: Record<string, boolean>;
  onSelect?: (id: string) => void;
  onToggleExpand?: (id: string) => void;
}

/**
 * A section whose children get their own submenu entries in the rail (as
 * opposed to a section like Customers/Settings, whose children live in an
 * in-page tab/route strip instead). A query-param tab's `tab` field is the
 * structural marker for this — see `CsmNavNode.tab`'s doc comment — so this
 * stays correct if another section adopts the same pattern later, with no
 * hardcoded id list to keep in sync.
 *
 * A route-tab section also opens as a dropdown for a user who sees one of its
 * shortcut children (e.g. Customer Health under Customers for a viewer — see
 * `CsmNavNode.shortcutTo`): a shortcut is not part of the in-page tab strip,
 * so the rail is the only place it can be offered. Its route tabs then appear
 * in the dropdown too, since the dropdown's parent no longer navigates.
 */
function isSubmenuSection(
  section: CsmNavSection,
  access: PortalAccess,
  previewOverrides?: Record<string, boolean>,
): boolean {
  if (!section.children?.length) return false;
  return (
    section.children.every((child) => Boolean(child.tab)) ||
    hasVisibleShortcutChild(section, access, previewOverrides)
  );
}

function pickActiveId(
  pathname: string,
  access: PortalAccess,
  previewOverrides?: Record<string, boolean>,
): string {
  if (pathname === "/" || pathname === "") return "dashboard";
  // A submenu section's own child (e.g. `operations.incidents`) gets its own
  // rail entry, so highlight *that* rather than the section — this is what
  // lets the nested item light up and the parent auto-expand. Every other
  // route (including a tab-less section's own child route, e.g.
  // `/customers/accounts`, which has no rail entry of its own) still
  // highlights the owning *section*. Routes with no owning section (e.g.
  // `/people/:id`, linked from all over the app) fall back to whichever
  // section was last active instead of hard-jumping to Dashboard.
  const match = navNodeMatchForPath(pathname);
  if (match?.node.tab !== undefined) return match.node.id;
  // A page this user reaches through a shortcut (Customer Health under
  // Customers, for a viewer) lights up the shortcut: the owner's own entry is
  // not in their rail at all.
  if (match) {
    const shortcut = visibleShortcutTo(match.node.id, access, previewOverrides);
    if (shortcut) return shortcut.id;
  }
  const section = navSectionForPath(pathname);
  // A route-tab section that opens as a dropdown for this user (see
  // isSubmenuSection) highlights the child in the dropdown, like Operations.
  // Everyone else keeps highlighting the section itself on its child routes
  // (e.g. a CS engineer on /customers/accounts), as before.
  if (
    section &&
    match &&
    match.node !== section &&
    section.children?.includes(match.node) &&
    isSubmenuSection(section, access, previewOverrides)
  ) {
    return match.node.id;
  }
  return section?.id ?? getLastSectionId();
}

export default function CsmSideBar({
  collapsed,
  expandedMenus,
  onSelect,
  onToggleExpand,
}: CsmSideBarProps): JSX.Element {
  const access = usePortalAccess();
  // An admin's own Feature Preview toggles (browser-local, see
  // featurePreview.ts) can promote a hidden/WIP nav entry to visible/usable
  // for them alone -- never for any other caller, and never touching the
  // deployment-wide config itself.
  const { overrides: previewOverrides } = useFeaturePreviewOverrides(useSafeCurrentUserId());
  const location = useLocation();
  const navigate = useNavTransition();
  const activeItem = pickActiveId(location.pathname, access, previewOverrides);
  useEffect(() => {
    // The persisted id is the fallback used for routes with no owning section
    // (see `pickActiveId`'s doc comment) -- it must stay a *section* id.
    // `activeItem` can be a submenu child's own dotted id (e.g.
    // `operations.incidents`); persisting that verbatim meant navigating to
    // an unrelated, section-less route later read the stale child id back as
    // the fallback and lit up/expanded the wrong (previous) section.
    const owningSectionId = activeItem.includes(".")
      ? activeItem.slice(0, activeItem.indexOf("."))
      : activeItem;
    setLastSectionId(owningSectionId);
  }, [activeItem]);

  // A submenu child (e.g. `operations.incidents`, rendered without its own
  // navigating `Link` — see below) reaches here through Oxygen's own
  // `onSelect`, dotted ids are how it's told apart from a flat top-level
  // item's id (never dotted) whose Link already handled the navigation
  // itself. A WIP child stays visible (so a deployment's config change is
  // still legible in the rail) but inert, same intent as a WIP top-level
  // section, just enforced here instead of structurally — Oxygen's own
  // collapsed-rail popover reads a nested item's id/icon/label straight off
  // its props, so it has to stay a plain `Sidebar.Item` rather than being
  // wrapped in a disabling `Box`/`Tooltip` the way a top-level WIP section is.
  const handleSelect = useCallback(
    (id: string): void => {
      if (id.includes(".") && featureState(id, access, previewOverrides) !== "wip") {
        const node = navNodeById(id);
        if (node) navigate(navNodeHref(node));
      }
      onSelect?.(id);
    },
    [navigate, onSelect, access, previewOverrides],
  );

  // A submenu section auto-expands the very first time one of its own
  // children becomes the active item — e.g. a fresh load landing directly on
  // a child route, before `onToggleExpand` has ever fired for that section —
  // since `expandedMenus` alone can't do this (it starts empty every
  // session). Only applied while the section has no explicit entry of its
  // own (`undefined`): once the user has toggled it at all (`toggleMenu`
  // always writes a real `true`/`false`), that choice wins even while one of
  // its children is still the active page. Forcing `true` unconditionally
  // here previously made collapsing a section impossible without first
  // navigating off its active child page — clicking the chevron flipped
  // `expandedMenus` correctly, but this memo immediately overwrote it back
  // to `true` on the very next render since `activeItem` hadn't changed.
  const effectiveExpandedMenus = useMemo(() => {
    const dot = activeItem.indexOf(".");
    if (dot === -1) return expandedMenus;
    const sectionId = activeItem.slice(0, dot);
    if (expandedMenus?.[sectionId] !== undefined) return expandedMenus;
    return { ...expandedMenus, [sectionId]: true };
  }, [expandedMenus, activeItem]);

  // The layout's toggle (Oxygen's useAppShell.toggleMenu) flips the stored
  // value, and for a section that is open only because of the auto-expand
  // above that stored value is still `undefined`: flipping it writes `true`,
  // which changes nothing on screen, so the first click on an auto-opened
  // section used to do nothing and only the second one closed it. Toggle
  // against what is actually shown instead: when the section is auto-open,
  // flip twice (undefined -> true -> false) so the first click closes it.
  // toggleMenu is a functional state update, so both flips apply in order.
  const handleToggleExpand = useCallback(
    (id: string): void => {
      if (!onToggleExpand) return;
      const autoOpened = expandedMenus?.[id] === undefined && effectiveExpandedMenus?.[id] === true;
      onToggleExpand(id);
      if (autoOpened) onToggleExpand(id);
    },
    [onToggleExpand, expandedMenus, effectiveExpandedMenus],
  );

  return (
    <Sidebar
      collapsed={collapsed}
      // Wider than Oxygen's own 250px default: a submenu child's label sits
      // under extra left padding (depth-based indent) plus its icon, and at
      // 250px the longest one ("Problem management") ran out of room and
      // clipped.
      width={280}
      activeItem={activeItem}
      expandedMenus={effectiveExpandedMenus}
      onSelect={handleSelect}
      onToggleExpand={handleToggleExpand}
    >
      <Sidebar.Nav>
        <Sidebar.Category>
          {
            /* `hidden` sections are filtered out entirely; `wip` ones stay
               rendered but disabled below. */
            visibleNavSections(access, previewOverrides)
              .map((item) => {
                // Only reachable once `item` has already resolved to
                // "enabled" (a `wip` item takes the branch below and returns
                // early), so this can never also be true for a WIP item --
                // no badge conflict to resolve.
                const itemPreviewedOnly = isPreviewedOnly(item.id, access, previewOverrides);
                const itemContent = (
                  <Sidebar.Item id={item.id}>
                    <Sidebar.ItemIcon>
                      <item.icon size={20} />
                    </Sidebar.ItemIcon>
                    {/* Plain string: Oxygen derives the collapsed-rail tooltip via
                        String(ItemLabel.children), so a wrapper element would render
                        as "[object Object]". */}
                    <Sidebar.ItemLabel>{item.label}</Sidebar.ItemLabel>
                    {itemPreviewedOnly && (
                      <Sidebar.ItemBadge color="primary">Preview</Sidebar.ItemBadge>
                    )}
                  </Sidebar.Item>
                );

                // WIP sections stay visible but disabled: no navigating Link, dimmed
                // and non-clickable (pointer events blocked on the inner box so no
                // click reaches Oxygen's select handler). The outer element is a
                // focusable div (tabIndex 0, aria-disabled) so keyboard users can
                // reach it and reveal the "work in progress" tooltip, which fires on
                // both hover and focus. Their routes render the coming-soon page
                // (see App.tsx's WipRouteGuard).
                if (featureState(item.id, access, previewOverrides) === "wip") {
                  return (
                    <Tooltip
                      key={item.id}
                      title={wipTooltip(item.label)}
                      placement="right"
                    >
                      <Box
                        aria-disabled
                        tabIndex={0}
                        sx={{ display: "block", cursor: "not-allowed" }}
                      >
                        <Box sx={{ opacity: 0.45, pointerEvents: "none" }}>
                          {itemContent}
                        </Box>
                      </Box>
                    </Tooltip>
                  );
                }

                // A submenu section (Operations, Security Center) renders its
                // children as nested `Sidebar.Item`s instead of navigating
                // directly: Oxygen shows a chevron and calls `onToggleExpand`
                // for any item with nested items rather than `onSelect`, so this
                // parent is deliberately NOT wrapped in a `Link` — only its
                // children (below) navigate. A section whose config has hidden
                // every one of its children falls through to the plain flat item
                // instead of rendering an entry with nothing to expand.
                const children = isSubmenuSection(item, access, previewOverrides)
                  ? visibleRailChildren(item, access, previewOverrides)
                  : [];
                if (children.length > 0) {
                  return (
                    <Sidebar.Item id={item.id} key={item.id}>
                      <Sidebar.ItemIcon>
                        <item.icon size={20} />
                      </Sidebar.ItemIcon>
                      <Sidebar.ItemLabel>{item.label}</Sidebar.ItemLabel>
                      {itemPreviewedOnly && (
                        <Sidebar.ItemBadge color="primary">Preview</Sidebar.ItemBadge>
                      )}
                      {children
                        // A tab listed under a sibling (`railParent`) is drawn by that sibling below.
                        .filter((c) => !c.railParent || !children.some((p) => p.id === c.railParent))
                        .flatMap((child) => {
                        // A tab's sub-tabs (Alerts under Incidents) are
                        // listed right after it, indented, while the tab or
                        // one of them is the current page. They are sibling
                        // items, not nested ones: an item with nested items
                        // only toggles in Oxygen, and the tab must still
                        // navigate.
                        const subTabs = child.tab
                          ? visibleNavChildren(child, access, previewOverrides).filter((sub) => Boolean(sub.tab))
                          : [];
                        const subTabsShown =
                          activeItem === child.id || subTabs.some((sub) => sub.id === activeItem);
                        // Tabs of the section that ask to be listed under this one: always shown.
                        const listedUnder = children.filter((c) => c.railParent === child.id);
                        return [
                          { node: child, isSubTab: false },
                          ...(subTabsShown ? subTabs : []).map((sub) => ({ node: sub, isSubTab: true })),
                          ...listedUnder.map((sub) => ({ node: sub, isSubTab: true })),
                        ];
                      }).map(({ node: child, isSubTab }: { node: CsmNavNode; isSubTab: boolean }) => {
                        const childWip =
                          featureState(child.id, access, previewOverrides) === "wip";
                        const childPreviewedOnly = isPreviewedOnly(
                          child.id,
                          access,
                          previewOverrides,
                        );
                        return (
                          <Sidebar.Item
                            id={child.id}
                            key={child.id}
                            // Oxygen indents by depth (2 + 2 per level); a sub-tab sits one level deeper.
                            sx={isSubTab ? { pl: 6 } : undefined}
                          >
                            {child.icon && (
                              <Sidebar.ItemIcon>
                                <child.icon size={isSubTab ? 16 : 18} />
                              </Sidebar.ItemIcon>
                            )}
                            <Sidebar.ItemLabel>{child.label}</Sidebar.ItemLabel>
                            {childWip && (
                              <Sidebar.ItemBadge color="warning">WIP</Sidebar.ItemBadge>
                            )}
                            {childPreviewedOnly && (
                              <Sidebar.ItemBadge color="primary">Preview</Sidebar.ItemBadge>
                            )}
                          </Sidebar.Item>
                        );
                      })}
                    </Sidebar.Item>
                  );
                }

                return (
                  <Link
                    key={item.id}
                    component={NavigateLink}
                    to={item.href}
                    color="inherit"
                    underline="none"
                  >
                    {itemContent}
                  </Link>
                );
              })
          }
        </Sidebar.Category>
      </Sidebar.Nav>

      {/* Legal footer lives at the bottom of the left rail so the main content
          area keeps its full height for meaningful work. Hidden when the rail
          is collapsed — the legal text won't fit the narrow rail. */}
      {!collapsed && (
        <Sidebar.Footer showDivider>
          <Box
            sx={{
              px: 2,
              py: 1.5,
              display: "flex",
              flexDirection: "column",
              gap: 0.5,
            }}
          >
            <Typography variant="caption" color="text.secondary">
              © {new Date().getFullYear()} {companyName()}. All rights reserved.
            </Typography>
            <Box sx={{ display: "flex", flexWrap: "wrap", columnGap: 1.5, rowGap: 0.25 }}>
              <Link
                href={TERMS_OF_SERVICE_URL}
                target="_blank"
                rel="noopener noreferrer"
                variant="caption"
                color="text.secondary"
                underline="hover"
              >
                Terms & Conditions
              </Link>
              <Link
                href={PRIVACY_POLICY_URL}
                target="_blank"
                rel="noopener noreferrer"
                variant="caption"
                color="text.secondary"
                underline="hover"
              >
                Privacy Policy
              </Link>
            </Box>
          </Box>
        </Sidebar.Footer>
      )}
    </Sidebar>
  );
}
