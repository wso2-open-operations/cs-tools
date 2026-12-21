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

import { useEffect, useMemo, useState, useSyncExternalStore, type JSX } from "react";
import { createPortal } from "react-dom";
import { useLocation } from "react-router";
import { Bug, FlaskConical, Settings, User } from "@wso2/oxygen-ui-icons-react";
import { featureState, isPreviewedOnly, navigableNavNodes, visibleNavSections, featureStateForPath } from "@config/featureFlags";
import { useFeaturePreviewOverrides } from "@config/featurePreview";
import { getReportIssueUrl } from "@config/reportIssueConfig";
import { usePortalAccess, useSafeCurrentUserId } from "@context/current-user/usePortalAccess";
import type { HostMenuItem, HostNavItem, HostSearchResult, HostShell } from "@context/host/HostContext";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import UserProfileModal from "@components/header/UserProfileModal";
import PreferencesDialog from "@components/header/PreferencesDialog";
import FeaturePreviewDialog from "@components/header/FeaturePreviewDialog";
import RecentViewsButton from "@features/csm-recent/components/RecentViewsButton";
import { currentPageEntry } from "@features/csm-recent/currentPageEntry";
import { useRecentViews, type RecentView } from "@features/csm-recent/hooks/useRecentViews";
import { caseIdLabel } from "@features/csm-cases/utils/caseIdentity";
import {
  classifyQuickCaseQuery,
  QUICK_CASE_MIN_QUERY_LEN,
  useQuickCaseSearch,
} from "@features/csm-cases/api/useQuickCaseSearch";
import {
  classifyQuickIncidentQuery,
  QUICK_INCIDENT_MIN_QUERY_LEN,
  useQuickIncidentSearch,
} from "@features/csm-operations/api/useQuickIncidentSearch";
import {
  classifyQuickChangeRequestQuery,
  QUICK_CHANGE_REQUEST_MIN_QUERY_LEN,
  useQuickChangeRequestSearch,
} from "@features/csm-operations/api/useQuickChangeRequestSearch";
import {
  classifyQuickProblemQuery,
  QUICK_PROBLEM_MIN_QUERY_LEN,
  useQuickProblemSearch,
} from "@features/csm-operations/api/useQuickProblemSearch";
import {
  classifyQuickConversationQuery,
  QUICK_CONVERSATION_MIN_QUERY_LEN,
  useQuickConversationSearch,
} from "@features/csm-projects/api/useQuickConversationSearch";

/** Results per kind handed to the host: its dropdown is shorter than Quick-nav. */
const PER_KIND = 5;

/** The host's view of its own top bar: where to draw buttons, and what is typed. */
function useShellView(shell: HostShell) {
  return useSyncExternalStore(shell.subscribe, shell.getSnapshot);
}

/** Hands the host the sections this user can open, as the portal's own sidebar would list them. */
function NavBridge({ shell }: { shell: HostShell }): null {
  const access = usePortalAccess();
  const { overrides } = useFeaturePreviewOverrides(useSafeCurrentUserId());
  const items = useMemo<HostNavItem[]>(
    () =>
      visibleNavSections(access, overrides)
        // A section a deployment marked as work in progress is drawn disabled in
        // the portal's own sidebar; the host menu has no disabled rows, so it is
        // left out rather than offered as a link to a "coming soon" page.
        .filter((section) => featureState(section.id, access, overrides) !== "wip")
        .map((section) => ({
          id: section.id,
          label: section.label,
          path: section.href,
          icon: section.icon,
          preview: isPreviewedOnly(section.id, access, overrides) || undefined,
        })),
    [access, overrides],
  );
  useEffect(() => shell.setNav(items), [shell, items]);
  useEffect(() => () => shell.setNav(null), [shell]);
  return null;
}

/**
 * Tells the host when the portal moves to another page, so the host's own
 * router (and with it its rail highlight, pin button and search) follows, and
 * hands it the page's title for pinning.
 */
function LocationBridge({ shell }: { shell: HostShell }): null {
  const location = useLocation();
  const recents = useRecentViews();
  const href = location.pathname + location.search;
  // A recorded entry carries the richer title (a case's subject); any other
  // page is named from the menu, as "Pin this page" does on its own.
  const title = recents.find((e) => e.href === href)?.title ?? currentPageEntry(location.pathname, location.search).title;
  // Also on mount: a page reached while this bridge was still loading, or
  // between a remount, would otherwise never be reported. Reporting a page the
  // host is already on is harmless; it reads the same address and stays put.
  useEffect(() => {
    shell.locationChanged();
  }, [shell, location.key]);
  useEffect(() => shell.setPageTitle(title), [shell, title]);
  useEffect(() => () => shell.setPageTitle(null), [shell]);
  return null;
}

/** The portal's own account-menu entries, added to the host's menu, with the dialogs they open. */
function AccountMenuBridge({ shell }: { shell: HostShell }): JSX.Element {
  const access = usePortalAccess();
  const [open, setOpen] = useState<"profile" | "preferences" | "preview" | null>(null);
  const isAdmin = access.isAdmin;
  useEffect(() => {
    const reportIssueUrl = getReportIssueUrl();
    const items: HostMenuItem[] = [
      { id: "profile", label: "Profile", icon: User, onSelect: () => setOpen("profile") },
      { id: "preferences", label: "Preferences", icon: Settings, onSelect: () => setOpen("preferences") },
    ];
    if (isAdmin) items.push({ id: "preview", label: "Feature Preview", icon: FlaskConical, onSelect: () => setOpen("preview") });
    if (reportIssueUrl) {
      items.push({
        id: "report-issue",
        label: "Report an issue",
        icon: Bug,
        onSelect: () => window.open(reportIssueUrl, "_blank", "noopener,noreferrer"),
      });
    }
    shell.setAccountMenu(items);
  }, [shell, isAdmin]);
  useEffect(() => () => shell.setAccountMenu(null), [shell]);
  const close = () => setOpen(null);
  return (
    <>
      <UserProfileModal open={open === "profile"} onClose={close} />
      <PreferencesDialog open={open === "preferences"} onClose={close} />
      {isAdmin && <FeaturePreviewDialog open={open === "preview"} onClose={close} />}
    </>
  );
}

/**
 * The portal's search, run for the text in the host's search box: the same five
 * searches Quick-nav runs, plus pinned, recent and menu pages, handed back as
 * plain rows for the host's dropdown.
 */
function SearchBridge({ shell, query }: { shell: HostShell; query: string }): null {
  const access = usePortalAccess();
  const { overrides } = useFeaturePreviewOverrides(useSafeCurrentUserId());
  const recents = useRecentViews();
  const trimmed = query.trim();
  const debounced = useDebouncedValue(trimmed, 180);
  const settled = debounced === trimmed;

  // An identifier-shaped query is looked up only where it belongs, as in Quick-nav.
  const exact =
    classifyQuickCaseQuery(debounced) !== "text"
      ? "case"
      : classifyQuickIncidentQuery(debounced) === "number"
        ? "incident"
        : classifyQuickProblemQuery(debounced) === "number"
          ? "problem"
          : classifyQuickChangeRequestQuery(debounced) === "number"
            ? "change_request"
            : classifyQuickConversationQuery(debounced) === "number"
              ? "conversation"
              : null;
  const runs = (kind: string) => exact === null || exact === kind;

  const cases = useQuickCaseSearch(runs("case") ? debounced : "");
  const incidents = useQuickIncidentSearch(access.canUseOperations && runs("incident") ? debounced : "");
  const changeRequests = useQuickChangeRequestSearch(access.canUseOperations && runs("change_request") ? debounced : "");
  const problems = useQuickProblemSearch(access.canUseOperations && runs("problem") ? debounced : "");
  const conversations = useQuickConversationSearch(runs("conversation") ? debounced : "");
  const loading =
    !settled ||
    cases.isFetching ||
    incidents.isFetching ||
    changeRequests.isFetching ||
    problems.isFetching ||
    conversations.isFetching;

  const results = useMemo<HostSearchResult[]>(() => {
    if (!trimmed || !settled) return [];
    const q = trimmed.toLowerCase();
    const matches = (...parts: (string | undefined)[]) => parts.some((p) => p?.toLowerCase().includes(q));
    const numbered = (
      kind: HostSearchResult["kind"],
      hits: { id: string; number?: string | null; subject: string }[] | undefined,
      minLength: number,
      path: (id: string) => string,
    ): HostSearchResult[] =>
      trimmed.length < minLength
        ? []
        : (hits ?? []).slice(0, PER_KIND).map((h) => ({
            key: `${kind}-${h.id}`,
            kind,
            label: h.number || h.subject,
            sublabel: h.number ? h.subject : undefined,
            path: path(h.id),
          }));
    const reachable = (e: RecentView) => featureStateForPath(e.href.split(/[?#]/)[0], access, overrides) !== "hidden";
    const fromRecents = (pinned: boolean): HostSearchResult[] =>
      recents
        .filter((e) => Boolean(e.pinned) === pinned && reachable(e) && matches(e.title, e.subtitle))
        .slice(0, PER_KIND)
        .map((e) => ({
          key: `${pinned ? "pin" : "rec"}-${e.kind}-${e.id}`,
          kind: pinned ? "pinned" : "recent",
          label: e.title,
          sublabel: e.subtitle,
          path: e.href,
        }));
    return [
      ...(trimmed.length < QUICK_CASE_MIN_QUERY_LEN
        ? []
        : (cases.data ?? []).slice(0, PER_KIND).map((c): HostSearchResult => {
            const idLabel = caseIdLabel(c);
            return {
              key: `case-${c.id}`,
              kind: "case",
              label: idLabel || c.subject,
              sublabel: idLabel ? c.subject : undefined,
              path: `/cases/${c.id}`,
            };
          })),
      ...numbered("incident", incidents.data, QUICK_INCIDENT_MIN_QUERY_LEN, (id) => `/operations/incidents/${id}`),
      ...numbered("change_request", changeRequests.data, QUICK_CHANGE_REQUEST_MIN_QUERY_LEN, (id) => `/operations/change-requests/${id}`),
      ...numbered("problem", problems.data, QUICK_PROBLEM_MIN_QUERY_LEN, (id) => `/operations/problems/${id}`),
      ...(trimmed.length < QUICK_CONVERSATION_MIN_QUERY_LEN
        ? []
        : (conversations.data ?? []).slice(0, PER_KIND).map((c): HostSearchResult => {
            const subject = c.initiatorName ? `Started by ${c.initiatorName}` : c.initialMessage || "(no initial message)";
            return {
              key: `conversation-${c.id}`,
              kind: "conversation",
              label: c.number || subject,
              sublabel: c.number ? subject : undefined,
              path: `/conversations/${c.id}`,
            };
          })),
      ...fromRecents(true),
      ...fromRecents(false),
      ...navigableNavNodes(access, overrides)
        .filter((n) => matches(n.label, n.sublabel))
        .slice(0, PER_KIND)
        .map((n): HostSearchResult => ({ key: `page-${n.id}`, kind: "page", label: n.label, sublabel: n.sublabel, path: n.href })),
    ];
  }, [
    trimmed,
    settled,
    recents,
    access,
    overrides,
    cases.data,
    incidents.data,
    changeRequests.data,
    problems.data,
    conversations.data,
  ]);

  useEffect(() => {
    shell.setSearchResults(trimmed ? { query: trimmed, loading, results } : null);
  }, [shell, trimmed, loading, results]);
  useEffect(() => () => shell.setSearchResults(null), [shell]);
  return null;
}

/**
 * Everything the portal's own header and sidebar did, handed to a host that
 * draws its own top bar and side menu (see `HostShell`). Rendered by AppLayout
 * in place of the header and sidebar, where the portal's providers are in scope.
 */
export default function HostShellBridge({ shell }: { shell: HostShell }): JSX.Element {
  const view = useShellView(shell);
  return (
    <>
      <NavBridge shell={shell} />
      <LocationBridge shell={shell} />
      <AccountMenuBridge shell={shell} />
      <SearchBridge shell={shell} query={view.searchQuery} />
      {/* Recently viewed is the portal's own; nothing in the host lists it. */}
      {view.actionsSlot && createPortal(<RecentViewsButton />, view.actionsSlot)}
    </>
  );
}
