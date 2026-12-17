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

import { Box, Button, Chip, TablePagination, Typography } from "@wso2/oxygen-ui";
import { ArrowLeft, Download } from "@wso2/oxygen-ui-icons-react";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type JSX,
  type ReactNode,
} from "react";
import { useLocation, useSearchParams } from "react-router";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useSuccessBanner } from "@context/success-banner/SuccessBannerContext";
import { useCurrentUser } from "@context/current-user/CurrentUserContext";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import ColumnCustomizerButton from "@components/column-customizer/ColumnCustomizerButton";
import {
  getColumnPreferencesUserKey,
  useColumnPreferences,
} from "@hooks/useColumnPreferences";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import { useFilterBarCollapsed } from "@hooks/useFilterBarCollapsed";
import { useIdTokenClaims } from "@hooks/useIdTokenClaims";
import { useNavTransition } from "@hooks/useNavTransition";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import { downloadCsv } from "@utils/csvExport";
import { useBackendApi } from "@api/backend/client";
import FilteredCsvExportButton from "@components/FilteredCsvExportButton";
import CasesFilterBar, {
  type CasesFilters,
} from "@features/csm-cases/components/CasesFilterBar";
import CasesList from "@features/csm-cases/components/CasesList";
import {
  CASE_OPTIONAL_COLUMNS,
  defaultCaseOptionalColumns,
  type CaseOptionalColumnId,
} from "@features/csm-cases/utils/caseListColumns";
import { caseCsvHeader, caseCsvRow } from "@features/csm-cases/utils/caseCsvColumns";
import { useGetCsmCases } from "@features/csm-cases/api/useGetCsmCases";
import {
  ASSIGNEE_FILTER_RESOLVED_EMPTY,
  buildCaseSearchFilters,
  mapCaseSearchViewToRow,
  resolveAssignedUserIds,
  resolveCaseFilterDates,
} from "@features/csm-cases/utils/caseSearchPayload";
import { useDirectoryUsers } from "@api/useDirectoryUsers";
import { ASSIGNEE_ME_TOKEN } from "@features/csm-cases/utils/assignee";
import { BE_MAX_PAGE_LIMIT } from "@constants/apiConstants";
import { visibleCaseTypes } from "@features/csm-cases/utils/caseType";
import {
  SERVICE_REQUEST_SEVERITY_OPTIONS,
  SEVERITY_OPTIONS,
} from "@features/csm-cases/utils/caseFilterOptions";
import {
  DEFAULT_CASES_FILTERS,
  readCasesFiltersFromUrl,
  writeCasesFiltersToUrl,
} from "@features/csm-cases/utils/casesFiltersUrl";
import {
  DEFAULT_CASES_SORT,
  type CasesSortField,
  type CasesSortOrder,
} from "@features/csm-cases/utils/casesSort";
import { stateLabel } from "@features/csm-dashboard/utils/abtDashboard";
import { WORK_STATE_LABEL } from "@features/csm-cases/utils/caseWorkState";
import RefreshButton from "@components/RefreshButton";
import type { BeCaseSearchPayload, BeCaseSearchResponse } from "@api/backend/types";
import type { CsmCaseRow } from "@features/csm-cases/types/csmCases";

const DEFAULT_ROWS_PER_PAGE = 20;
const ROWS_PER_PAGE_OPTIONS = [10, DEFAULT_ROWS_PER_PAGE, BE_MAX_PAGE_LIMIT];
// 1-based in the URL (`?page=2` is the second page) so a missing param is
// the first page. `perPage` is omitted at the default of 20; a chosen size
// is also stored per user so a later visit with a clean URL keeps it.
const PAGE_PARAM = "page";
const PER_PAGE_PARAM = "perPage";

function rowsPerPageStorageKey(viewId: string, userKey: string): string {
  return `csm:${userKey}:${viewId}:rowsPerPage`;
}

function readPageParam(raw: string | null): number {
  if (raw == null || raw === "") return 0;
  const n = Number(raw);
  // URL is 1-based. Anything that isn't a positive integer is the first page.
  if (!Number.isInteger(n) || n <= 1) return 0;
  return n - 1;
}

function readRowsPerPage(raw: string | null): number | null {
  if (raw == null || raw === "") return null;
  const n = Number(raw);
  return ROWS_PER_PAGE_OPTIONS.includes(n) ? n : null;
}

function loadStoredRowsPerPage(key: string): number | null {
  try {
    return readRowsPerPage(window.localStorage.getItem(key));
  } catch {
    return null;
  }
}

function saveStoredRowsPerPage(key: string, rowsPerPage: number): void {
  try {
    window.localStorage.setItem(key, String(rowsPerPage));
  } catch {
    // Storage full or blocked — the choice still holds for this visit via
    // the URL write below.
  }
}

// URL params owned by the filter state; cleared/rewritten on change while any
// other params (e.g. a `tab` selection) are preserved. Must cover every key
// `writeCasesFiltersToUrl` can write — a key missing here never gets deleted
// when its filter clears back to empty/null, so the stale URL value keeps
// getting read back on the next render, making that one filter look
// impossible to fully clear (found via workStates: selecting a work state
// then trying to deselect it back to none silently failed because
// `workStates` wasn't in this list).
const FILTER_PARAM_KEYS = [
  "search",
  "severities",
  "states",
  "excludeStates",
  "types",
  "assignees",
  "workStates",
  "projects",
  "engagementTypes",
  "salesRegions",
  "products",
  "csTeams",
  "sreTeams",
  "tags",
  "excludeTags",
  "onboardingStatuses",
  "slaPctGte",
  "slaPctLte",
  "escalation",
  "escalationLevels",
  "projectTypes",
  "createdFrom",
  "createdTo",
  "updatedFrom",
  "updatedTo",
  "closedFrom",
  "closedTo",
  // Same class of bug as `workStates` above, found the same way while
  // live-verifying the unified Advanced-mode row builder: removing the last
  // `filters.advancedFilters` row (or the last `anyOfBranches` OR-group) —
  // e.g. a "Created by is me" row with no typed `CasesFilters` slot to fall
  // back to — silently did nothing, because `af`/`anyOf` were missing here.
  // `writeCasesFiltersToUrl` only ever *sets* these two once there's at
  // least one row/branch again; it never explicitly clears them, so without
  // an explicit `delete` here first, the stale value from the previous URL
  // just kept getting read back on the next render.
  "af",
  "anyOf",
] as const;

interface CsmIssuesViewProps {
  /** Optional heading shown on the left of the header row. */
  title?: string;
  /** Optional right-aligned actions (e.g. a "Create" button). */
  actions?: ReactNode;
  /** Plural noun for the count subtitle / empty states. Default "cases". */
  entityNoun?: string;
  /** Filter values forced onto every query and hidden from the user (e.g. a
   *  locked case type or project). Merged over the user's URL filters. */
  lockedFilters?: Partial<CasesFilters>;
  /** Hide the case-type filter control (use when `lockedFilters` fixes it). */
  hideTypeFilter?: boolean;
  /**
   * Case type(s) to pre-select the FIRST time this view loads with no `types`
   * param in the URL at all -- unlike `lockedFilters`, this is a starting
   * point the user's own control can freely change (and once they do, their
   * choice round-trips through the URL like any other filter). Only
   * meaningful when the type control is visible (`!hideTypeFilter`); a
   * caller that locks and hides the type filter has no use for a separate
   * "default" on top of that lock. `CsmCasesPage` (Support) is the only
   * current user: it wants "Case" pre-selected on a fresh visit, but every
   * other type still one click away.
   */
  defaultCaseTypes?: CasesFilters["caseTypes"];
  /** Label for the case-type filter control; see `CasesFilterBar`'s own
   * `typeFilterLabel` doc comment. Defaults to "Type". */
  typeFilterLabel?: string;
  /** Hide the project filter control (use when the view is project-scoped). */
  hideProjectFilter?: boolean;
  /**
   * Hide the "Onboarding status"/"CRE Team"/"SRE Team" Simple-mode controls
   * — see `CasesFilterBar`'s own doc comments. Pass when the view is
   * already scoped to one project (all three are per-project attributes,
   * so filtering by them on a single-project view is a no-op).
   */
  hideOnboardingStatusFilter?: boolean;
  hideCreTeamFilter?: boolean;
  hideSreTeamFilter?: boolean;
  /** Show the engagement-type sub-filter (pass when the view is locked to engagement cases). */
  showEngagementTypeFilter?: boolean;
  /** Show the Sales Region multi-select (opt-in; only the Engagements page passes it). */
  showSalesRegionFilter?: boolean;
  /**
   * Force the Severity filter/column on or off, overriding the default
   * "only when `lockedFilters.caseTypes` is locked to `case`" rule below.
   * For a caller whose type filter is *unlocked and visible* (e.g. the
   * project Work items tab, which spans every case type but lets the user
   * narrow it with the "Work item type" control) that default would always
   * read false, permanently hiding Severity even once the user filters
   * down to just Cases. Pass `true` there — Severity is still a genuinely
   * useful control on a mixed list (non-case rows simply have no severity
   * to match, so picking a value implicitly narrows to cases, same as
   * picking "Case" in the type control would) — or `false` to force it off
   * regardless of the lock.
   */
  showSeverityFilter?: boolean;
  /** Base path for row detail links. Defaults to "/cases". */
  detailBasePath?: string;
  /** Hide the Severity column in the list (severity is a support-case
   * concept — SRA and Engagements don't surface it, but the main case list
   * keeps it). */
  hideSeverityColumn?: boolean;
  /**
   * Suppress this view's own "Back" button. Set when embedding this view as
   * a sub-tab of a page that already renders its own page-level Back button
   * (e.g. a project's Work items tab) — `location.state.from` is set on the
   * *route*, not per-tab, so an embedded view still sees it and would
   * otherwise render a second, redundant Back button pointing at the exact
   * same destination as the outer page's.
   */
  hideBackButton?: boolean;
  /**
   * Opt into the "Customise columns" control for this view's list (add,
   * remove, and reorder the optional columns between Subject and State),
   * persisted per user via `useColumnPreferences`. Off by default — enable
   * per view deliberately rather than changing every `CsmIssuesView` caller
   * (cases, service requests, security reports) at once. `columnsViewId`
   * must be unique across enabled views (defaults to `entityNoun`).
   */
  enableColumnCustomization?: boolean;
  /** Storage key suffix for this view's column layout. Defaults to
   * `entityNoun`; override only if two enabled views would otherwise share
   * an `entityNoun`. */
  columnsViewId?: string;
}

/**
 * Shared issues list: the cases filter bar + list + pagination, backed by
 * `POST /cases/search`. Reused for the all-cases page, the per-type lists
 * (service requests, security reports) and the project-scoped issues tab —
 * each just supplies `lockedFilters` (and hides the now-fixed control) so the
 * one component covers every "list issues of kind X" surface.
 */
export default function CsmIssuesView({
  title,
  actions,
  entityNoun = "cases",
  lockedFilters,
  hideTypeFilter,
  defaultCaseTypes,
  typeFilterLabel,
  hideProjectFilter,
  hideOnboardingStatusFilter,
  hideCreTeamFilter,
  hideSreTeamFilter,
  showEngagementTypeFilter,
  showSalesRegionFilter,
  showSeverityFilter: showSeverityFilterOverride,
  detailBasePath,
  hideSeverityColumn,
  hideBackButton,
  enableColumnCustomization,
  columnsViewId,
}: CsmIssuesViewProps): JSX.Element {
  const [searchParams, setSearchParams] = useSearchParams();
  // `defaultCaseTypes` seeds the type selection only while the URL carries no
  // `types` param at all, and is applied to the very FIRST render's `filters`
  // (below) so the first search is already the default-typed one rather than
  // an unfiltered one that a post-mount URL write then replaces. `armed`
  // distinguishes "fresh visit" from "the user cleared the type filter back to
  // every type" -- both just look like "no `types` param": it disarms for good
  // the first time a render sees a `types` param (an explicit link, or the URL
  // write below landing), so a later clear is never re-seeded. The URL write
  // is kept so the address bar / back button carry the selection like every
  // other filter. Disarming is the guarded set-during-render pattern, not an
  // effect, so no render in between sees a stale "armed" flag.
  const [defaultTypesArmed, setDefaultTypesArmed] = useState(true);
  const urlHasTypes = searchParams.has("types");
  if (defaultTypesArmed && urlHasTypes) setDefaultTypesArmed(false);
  const seedTypes =
    defaultTypesArmed && !urlHasTypes && !hideTypeFilter && !!defaultCaseTypes?.length;
  const seedTypesKey = seedTypes ? (defaultCaseTypes ?? []).join(",") : "";
  const filters = useMemo<CasesFilters>(() => {
    const parsed = readCasesFiltersFromUrl(searchParams);
    // Sales Region only has a control on views that opt in. A value arriving
    // through a shared URL or a saved view on any other list would filter
    // results the user cannot see or clear, and the other data source rejects
    // the filter outright, so it is dropped here for query and display alike.
    const fromUrl = showSalesRegionFilter ? parsed : { ...parsed, salesRegions: [] };
    if (!seedTypesKey) return fromUrl;
    return { ...fromUrl, caseTypes: seedTypesKey.split(",") as CasesFilters["caseTypes"] };
  }, [searchParams, seedTypesKey, showSalesRegionFilter]);
  useEffect(() => {
    if (!seedTypesKey) return;
    const next = new URLSearchParams(searchParams);
    next.set("types", seedTypesKey);
    setSearchParams(next, { replace: true });
  }, [searchParams, seedTypesKey, setSearchParams]);

  const location = useLocation();
  const navigate = useNavTransition();
  // Set by DashboardWidgetTile's count/pie/bar click-throughs, since this
  // view has no dashboard context of its own (unlike the dashboard's
  // list-shape widget, whose embedded CasesList sets the same `from` shape
  // pointing at the dashboard itself). `location.state` belongs to the
  // *route*, not this component, so when this view is embedded as a
  // project's Work items sub-tab it still sees whatever `from` the project
  // page itself was reached with -- callers embedding it that way must pass
  // `hideBackButton`, since the outer page already renders its own Back
  // button to the same destination.
  const backTo = (location.state as { from?: string } | null)?.from;

  const currentUser = useCurrentUser().user;
  const currentUserEmail = useIdTokenClaims()?.email;
  const currentUserId = currentUser?.id;
  const paginationUserKey = getColumnPreferencesUserKey({
    id: currentUserId,
    email: currentUserEmail,
  });
  // Same view id the column picker uses, so each list (cases, service
  // requests, a project's work items) remembers its own page size.
  const rowsStorageKey = rowsPerPageStorageKey(
    columnsViewId ?? entityNoun,
    paginationUserKey,
  );

  // Hydrate once from the URL (back from a case, or a reloaded list tab)
  // and, for the page size only, from the last size this user chose.
  const [page, setPage] = useState(() => readPageParam(searchParams.get(PAGE_PARAM)));
  const [rowsPerPage, setRowsPerPage] = useState(
    () =>
      readRowsPerPage(searchParams.get(PER_PAGE_PARAM)) ??
      loadStoredRowsPerPage(rowsStorageKey) ??
      DEFAULT_ROWS_PER_PAGE,
  );
  // The storage key is "anonymous" until the signed-in user resolves. When
  // it changes, pick up that user's saved page size — unless this visit's
  // URL already names one, which wins for the link they actually opened.
  const [prevRowsStorageKey, setPrevRowsStorageKey] = useState(rowsStorageKey);
  if (prevRowsStorageKey !== rowsStorageKey) {
    setPrevRowsStorageKey(rowsStorageKey);
    if (readRowsPerPage(searchParams.get(PER_PAGE_PARAM)) == null) {
      // No saved size for this identity means the default, not whatever the
      // previous (often anonymous) identity had on screen. Otherwise the
      // effect below would store that inherited size under the new key.
      setRowsPerPage(loadStoredRowsPerPage(rowsStorageKey) ?? DEFAULT_ROWS_PER_PAGE);
    }
  }
  // Bulk row selection, backing the "Export selected" action: a user ticks
  // specific rows (possibly across more than one page) and exports only those,
  // rather than the whole current filter. Keyed by row id -> the row itself
  // (not just a `Set<string>` of ids), since a selected row may scroll off the
  // current page as the user pages/sorts/re-filters — holding the row data
  // itself is what lets "Export selected" build a CSV with no extra fetch, from
  // whatever page(s) each selected row was actually seen on. Deliberately not
  // cleared on filter/sort/page changes; only the explicit "Clear selection"
  // action resets it, so selecting across several pages of the same filter
  // actually works.
  const [selectedRows, setSelectedRows] = useState<Map<string, CsmCaseRow>>(
    () => new Map(),
  );
  const selectedRowIds = useMemo(() => new Set(selectedRows.keys()), [selectedRows]);
  const toggleRow = useCallback((row: CsmCaseRow): void => {
    setSelectedRows((prev) => {
      const next = new Map(prev);
      if (next.has(row.id)) next.delete(row.id);
      else next.set(row.id, row);
      return next;
    });
  }, []);
  const toggleAllOnPage = useCallback((checked: boolean, rows: CsmCaseRow[]): void => {
    setSelectedRows((prev) => {
      const next = new Map(prev);
      rows.forEach((row) => {
        if (checked) next.set(row.id, row);
        else next.delete(row.id);
      });
      return next;
    });
  }, []);
  const clearSelection = useCallback((): void => setSelectedRows(new Map()), []);
  const [sortField, setSortField] = useState<CasesSortField>(
    DEFAULT_CASES_SORT.field,
  );
  const [sortOrder, setSortOrder] = useState<CasesSortOrder>(
    DEFAULT_CASES_SORT.order,
  );

  // Writes `page` / `perPage` onto the current query string. Called from the
  // pagination and sort handlers, not from an effect: an effect races any
  // filter update that also calls `setSearchParams` in the same turn, and
  // the later navigate drops the filter. `replace` keeps a single history
  // entry for the list, which is what Back from a case returns to.
  const writePaginationToUrl = useCallback(
    (nextPage: number, nextRows: number) => {
      const next = new URLSearchParams(searchParams);
      if (nextPage <= 0) next.delete(PAGE_PARAM);
      else next.set(PAGE_PARAM, String(nextPage + 1));
      if (nextRows === DEFAULT_ROWS_PER_PAGE) next.delete(PER_PAGE_PARAM);
      else next.set(PER_PAGE_PARAM, String(nextRows));
      if (next.toString() !== searchParams.toString()) {
        setSearchParams(next, { replace: true });
      }
    },
    [searchParams, setSearchParams],
  );

  const setFilters = useCallback(
    (next: CasesFilters) => {
      setPage(0);
      // Preserve any non-filter params (e.g. the active project-detail tab
      // and the chosen page size). A new filter starts back at the first page.
      const merged = new URLSearchParams(searchParams);
      FILTER_PARAM_KEYS.forEach((k) => merged.delete(k));
      merged.delete(PAGE_PARAM);
      writeCasesFiltersToUrl(next).forEach((v, k) => merged.set(k, v));
      setSearchParams(merged, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  // Remember the page size for the next visit that arrives without `perPage`.
  useEffect(() => {
    saveStoredRowsPerPage(rowsStorageKey, rowsPerPage);
  }, [rowsStorageKey, rowsPerPage]);

  // Set during render when the loaded result no longer contains `page`.
  // The URL write happens in an effect so it is not a navigate during
  // render, and only for this clamp — a general pagination effect races
  // filter updates that also call `setSearchParams`.
  // The clamp is recorded in state (a fresh object per clamp, set during
  // render); the ref remembers which clamp the effect has already written so
  // later effect re-runs do not replay it.
  const [clampedPage, setClampedPage] = useState<{ page: number } | null>(null);
  const writtenClampRef = useRef<{ page: number } | null>(null);
  useEffect(() => {
    if (clampedPage == null || writtenClampRef.current === clampedPage) return;
    writtenClampRef.current = clampedPage;
    writePaginationToUrl(clampedPage.page, rowsPerPage);
  }, [clampedPage, rowsPerPage, writePaginationToUrl]);

  const { canWrite, canViewSecurityReportCases } = usePortalAccess();

  // Severity (S1-S4) is a support-case and service-request concept, so the
  // severity filter is by default only shown on those lists — i.e. when the
  // surrounding view locks the record type to `case` or `service_request`.
  // Every other list (engagements, security reports) hides it, unless the caller
  // overrides with `showSeverityFilter` (see its own doc comment — the
  // project Work items tab does this since its type filter is unlocked and
  // visible rather than fixed via `lockedFilters`).
  const showSeverityFilter =
    showSeverityFilterOverride ??
    (lockedFilters?.caseTypes?.length === 1 &&
      (lockedFilters.caseTypes[0] === "case" ||
        lockedFilters.caseTypes[0] === "service_request"));

  const debouncedSearch = useDebouncedValue(filters.search, 300);
  // User filters (debounced search) with the locked overrides applied last so
  // the fixed type/project can't be widened by a stale URL value.
  const queryFilters = useMemo<CasesFilters>(
    () => {
      const merged: CasesFilters = {
        ...filters,
        search: debouncedSearch,
        // The severity control is hidden for non-case lists, so don't let a
        // stale `severities` value from a shared URL silently filter those
        // results.
        ...(showSeverityFilter ? {} : { severities: [] }),
        ...lockedFilters,
        // `lockedFilters.caseTypes` still drives the severity-filter/column
        // hints above (both keyed off the raw `lockedFilters` prop, not this
        // merged query) even when the type control itself is visible
        // (Support/`CsmCasesPage` — see its own doc comment) — but the
        // *query* must not be pinned to that lock once the user has a real,
        // working control to pick a different type from, or the control
        // would be visible yet functionally inert (picking a type would
        // silently have no effect on the results). Every other caller pairs
        // a `caseTypes` lock with `hideTypeFilter`, so this only changes
        // behavior for the one caller that doesn't.
        ...(hideTypeFilter ? {} : { caseTypes: filters.caseTypes }),
      };
      // An unlocked, empty type selection means "no type filter applied" from
      // the FE's perspective (every issue type shown — this is the only
      // unlocked, multi-type view; every other CsmIssuesView caller locks
      // `caseTypes` to a single value and hides the control). But
      // `useGetCsmCases` omits an empty `caseTypes` from the search payload
      // entirely, and the entity-service defaults an absent/empty `types`
      // filter to support cases only (`default_case`) rather than "no
      // restriction" — so an omitted filter silently narrows the result to
      // one type instead of returning all of them. Send every known type
      // explicitly in that case so the BE default can't kick in. Narrowed to
      // this caller's visible types (see visibleCaseTypes's own doc comment)
      // so a caller without security-report access doesn't get the whole
      // search 403'd by asking for a type they can't see.
      if (merged.caseTypes.length === 0) {
        merged.caseTypes = visibleCaseTypes(canViewSecurityReportCases);
      }
      return merged;
    },
    [
      filters,
      debouncedSearch,
      showSeverityFilter,
      lockedFilters,
      hideTypeFilter,
      canViewSecurityReportCases,
    ],
  );

  const {
    data,
    isLoading,
    isFetching,
    isError,
    error,
    refetch,
    dataUpdatedAt,
  } = useGetCsmCases(queryFilters, page, rowsPerPage, true, sortOrder, sortField);

  const handleSortFieldChange = (field: CasesSortField): void => {
    setSortField(field);
    setPage(0);
    writePaginationToUrl(0, rowsPerPage);
  };

  const handleSortOrderChange = (order: CasesSortOrder): void => {
    setSortOrder(order);
    setPage(0);
    writePaginationToUrl(0, rowsPerPage);
  };

  // Only seeds chip labels for assignees already selected (e.g. from a shared
  // URL); the picker searches the directory itself once opened. So hold the
  // directory fetch until there is a selected email to label (`@me` has its
  // own "Me" label).
  const { data: directoryUsers } = useDirectoryUsers({
    enabled: filters.assignees.some((a) => a !== ASSIGNEE_ME_TOKEN),
  });
  const { showError } = useErrorBanner();
  const hasShownErrorRef = useRef(false);

  // Export CSV: pages `/cases/search` with the exact same filters/sort as the
  // listing above (`buildCaseSearchFilters`/`resolveAssignedUserIds` are the
  // same helpers `useGetCsmCases` uses), independent of the table's own
  // page/rowsPerPage — the export always fetches the *whole* filtered result
  // set, not whatever page happens to be on screen. See
  // `useFilteredCsvExport`/`fetchAllPages` for the paging + truncation logic.
  const api = useBackendApi();
  const [isFiltersOpen, setIsFiltersOpen] = useFilterBarCollapsed(
    "cases",
    getColumnPreferencesUserKey({ id: currentUserId, email: currentUserEmail }),
    true,
  );

  // "Customise columns" — off unless a caller opts in (see `enableColumnCustomization`'s
  // doc). `showSeverityColumn` mirrors the exact gate `CasesList` itself is given below
  // (`hideSeverityColumn`) so the picker can never offer a Severity column that would
  // just render "—" for every row.
  const showSeverityColumn = !hideSeverityColumn;
  // Every current caller of this view locks the case type via `lockedFilters` (Case, SR,
  // SRA, Engagements each fix `caseTypes` to one value) — the Type column would then show
  // the same chip on every row, so it's still offered (a legacy row that predates type
  // tagging renders "—" there, which is a genuine signal) but left off by default. An
  // unlocked, multi-type view (none exists among today's callers) would want it on by
  // default, hence the `isLockedToSingleType` check rather than hard-coding this off.
  const isLockedToSingleType = lockedFilters?.caseTypes?.length === 1;
  const availableOptionalColumns: CaseOptionalColumnId[] = [
    "product",
    "type",
    "issueType",
    ...(showSeverityColumn ? (["severity"] as const) : []),
    "assignee",
    "createdBy",
    "customer",
    "createdAt",
    "escalationLevel",
  ];
  const defaultVisibleOptionalColumns: CaseOptionalColumnId[] = [
    "product",
    ...(isLockedToSingleType ? [] : (["type"] as const)),
    ...(showSeverityColumn ? (["severity"] as const) : []),
  ];
  const columnPrefs = useColumnPreferences({
    viewId: `case-list:${columnsViewId ?? entityNoun}`,
    userKey: getColumnPreferencesUserKey({ id: currentUserId, email: currentUserEmail }),
    columns: availableOptionalColumns.map((id) => ({ id, label: CASE_OPTIONAL_COLUMNS[id].label })),
    defaultVisibleIds: defaultVisibleOptionalColumns,
  });
  const exportSearch = queryFilters.search.trim();
  // Relative dates resolved once per export, on its first page (offset 0;
  // pages are fetched one after another), so an export running over the
  // viewer's local midnight keeps one date window for every page instead of
  // skipping or repeating cases at the page boundaries.
  const exportDateFiltersRef = useRef<CasesFilters | null>(null);
  const fetchCasesExportPage = useCallback(
    async (offset: number, limit: number) => {
      if (offset === 0 || exportDateFiltersRef.current === null) {
        exportDateFiltersRef.current = resolveCaseFilterDates(queryFilters, new Date());
      }
      const exportDateFilters = exportDateFiltersRef.current;
      // Re-resolved per page when an assignee filter is active — a small,
      // deterministic, targeted `/users/search` by email, not a directory
      // scan — rather than caching it across pages, so the export can never
      // serve a stale resolution if this closure is reused across a filter
      // change mid-export (it isn't today, but this keeps that safe by
      // construction rather than by care).
      let assignedUserIds: string[] | undefined;
      if (queryFilters.assignees.length > 0) {
        const resolved = await resolveAssignedUserIds(
          api,
          queryFilters.assignees,
          currentUserId,
        );
        if (resolved === ASSIGNEE_FILTER_RESOLVED_EMPTY) {
          return { items: [] as CsmCaseRow[], total: 0 };
        }
        assignedUserIds = resolved;
      }
      const res = await api.post<BeCaseSearchPayload, BeCaseSearchResponse>(
        "/cases/search",
        {
          pagination: { offset, limit },
          sortBy: { field: sortField, order: sortOrder },
          filters: buildCaseSearchFilters(
            exportDateFilters,
            exportSearch,
            assignedUserIds,
          ),
        },
      );
      const items = (res.cases ?? []).map((c) => mapCaseSearchViewToRow(c, currentUserEmail));
      return { items, total: res.total };
    },
    [api, queryFilters, exportSearch, sortField, sortOrder, currentUserId, currentUserEmail],
  );

  // The export mirrors the list: the same optional columns, in the same order,
  // that `CasesList` is given below -- the user's own column layout when this
  // view has the column picker, else the list's default. Without this the export
  // had a fixed column set and ignored what the user had chosen to show.
  const exportOptionalColumns: CaseOptionalColumnId[] = enableColumnCustomization
    ? columnPrefs.visibleColumns.map((c) => c.id as CaseOptionalColumnId)
    : defaultCaseOptionalColumns(!!hideSeverityColumn);
  const exportHeader = useMemo(
    () => caseCsvHeader(exportOptionalColumns),
    // `exportOptionalColumns` is rebuilt every render; its content is the key.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [exportOptionalColumns.join(",")],
  );
  const caseToCsvRow = useCallback(
    (c: CsmCaseRow): string[] => {
      const fmt = (ts: string | undefined) =>
        formatBackendTimestampForDisplay(ts, {
          year: "numeric",
          month: "short",
          day: "numeric",
          hour: "2-digit",
          minute: "2-digit",
        }) ?? "";
      const stateText =
        stateLabel(c.state) +
        (c.state === "work_in_progress" && c.workState
          ? ` (${WORK_STATE_LABEL[c.workState]})`
          : "");
      // Resolved = moved to solution proposed (kept through closure); Closed only once closed.
      return caseCsvRow(c, exportOptionalColumns, stateText, fmt);
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [exportOptionalColumns.join(",")],
  );

  const { showSuccess } = useSuccessBanner();
  // Export selected: no paging needed — every selected row's data is already
  // held in `selectedRows` (see its own doc comment), so this builds and
  // downloads the CSV directly, unlike the filtered "Export CSV" action
  // above, which has to page the search endpoint to exhaust the filter.
  const handleExportSelected = useCallback((): void => {
    const rows = Array.from(selectedRows.values()).map(caseToCsvRow);
    const timestamp = new Date().toISOString().replace(/[:.]/g, "-");
    const filename = `${entityNoun.replace(/\s+/g, "-")}-selected-export-${timestamp}.csv`;
    downloadCsv(exportHeader, rows, filename);
    showSuccess(`Exported ${rows.length.toLocaleString()} selected ${entityNoun} to CSV.`);
  }, [selectedRows, caseToCsvRow, exportHeader, entityNoun, showSuccess]);

  useEffect(() => {
    if (isError && !hasShownErrorRef.current) {
      hasShownErrorRef.current = true;
      showError(`Could not load ${entityNoun}.`, error);
    }
    if (!isError) hasShownErrorRef.current = false;
  }, [isError, error, showError, entityNoun]);

  const cases = data?.cases ?? [];

  const availableAssigneeUsers = useMemo(() => {
    const list = (directoryUsers ?? [])
      .filter((u) => u.name)
      .map((u) => ({ name: u.name, email: u.email }));
    list.sort((a, b) => a.name.localeCompare(b.name));
    return list;
  }, [directoryUsers]);

  const availableProjects = useMemo(() => {
    const byId = new Map<string, string>();
    (data?.cases ?? []).forEach((c) => {
      if (c.projectId) byId.set(c.projectId, c.projectName || c.projectId);
    });
    return Array.from(byId, ([id, name]) => ({ id, name }));
  }, [data?.cases]);

  const total = data?.total ?? 0;
  const lastPage = total === 0 ? 0 : Math.ceil(total / rowsPerPage) - 1;
  // Clamp to the last valid page when the loaded set shrinks (filter change, rows
  // closing). React's documented pattern for adjusting state from changed inputs
  // is a guarded set during render — not an effect (the lint rule forbids
  // setState in effects); React re-renders before committing, so it's not a
  // user-visible extra paint.
  if (data !== undefined && !data.hasMore && page > lastPage) {
    setClampedPage({ page: lastPage });
    setPage(lastPage);
  }
  const paginationCount = data === undefined || data.hasMore ? -1 : total;

  const handleChangeRowsPerPage = (e: ChangeEvent<HTMLInputElement>): void => {
    const nextRows = parseInt(e.target.value, 10);
    setRowsPerPage(nextRows);
    setPage(0);
    writePaginationToUrl(0, nextRows);
  };

  const breachedCount = cases.filter(
    (c) => c.minutesToBreach < 0 && c.state !== "closed",
  ).length;
  const rangeStart = total === 0 ? 0 : page * rowsPerPage + 1;
  const rangeEnd = page * rowsPerPage + cases.length;

  const subtitle =
    isLoading
      ? null
      : total === 0
        ? `No ${entityNoun}`
        : `Showing ${rangeStart}–${rangeEnd} of ${total}`;

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 3 }}>
      {backTo && !hideBackButton && (
        <Button
          variant="text"
          size="small"
          startIcon={<ArrowLeft size={16} />}
          onClick={() => navigate(backTo)}
          sx={{ alignSelf: "flex-start" }}
        >
          Back
        </Button>
      )}
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 2,
          flexWrap: "wrap",
        }}
      >
        <Box>
          {title && <Typography variant="h5">{title}</Typography>}
          {subtitle != null && (
            <Typography variant="body2" color="text.secondary">
              {subtitle}
            </Typography>
          )}
        </Box>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
          {breachedCount > 0 && (
            <Chip size="small" color="error" label={`${breachedCount} breached`} />
          )}
          <RefreshButton
            onRefresh={() => void refetch()}
            isFetching={isFetching}
            updatedAt={dataUpdatedAt}
            label={`Refresh ${entityNoun}`}
          />
          {canWrite && (
            <FilteredCsvExportButton<CsmCaseRow>
              entityName={entityNoun.replace(/\s+/g, "-")}
              entityNounPlural={entityNoun}
              header={exportHeader}
              toRow={caseToCsvRow}
              fetchPage={fetchCasesExportPage}
              disabled={isError || total === 0}
            />
          )}
          {actions}
        </Box>
      </Box>

      <CasesFilterBar
        filters={filters}
        onChange={setFilters}
        onReset={() => setFilters(DEFAULT_CASES_FILTERS)}
        isFiltersOpen={isFiltersOpen}
        onFiltersToggle={() => setIsFiltersOpen(!isFiltersOpen)}
        availableAssigneeUsers={availableAssigneeUsers}
        availableProjects={availableProjects}
        showSeverityFilter={showSeverityFilter}
        // Service requests have no S0, so it is not offered as a new pick.
        // A shared URL or saved view can still carry `severities=S0`, so keep
        // it listed while selected, otherwise the user could not deselect it.
        severityOptions={
          lockedFilters?.caseTypes?.length === 1 &&
          lockedFilters.caseTypes[0] === "service_request"
            ? filters.severities.includes("S0")
              ? SEVERITY_OPTIONS
              : SERVICE_REQUEST_SEVERITY_OPTIONS
            : SEVERITY_OPTIONS
        }
        hideTypeFilter={hideTypeFilter}
        typeFilterLabel={typeFilterLabel}
        hideProjectFilter={hideProjectFilter}
        hideOnboardingStatusFilter={hideOnboardingStatusFilter}
        hideCreTeamFilter={hideCreTeamFilter}
        hideSreTeamFilter={hideSreTeamFilter}
        showEngagementTypeFilter={showEngagementTypeFilter}
        showSalesRegionFilter={showSalesRegionFilter}
      />

      {canWrite && selectedRows.size > 0 && (
        <Box sx={{ display: "flex", alignItems: "center", gap: 2, flexWrap: "wrap" }}>
          <Typography variant="body2" color="text.secondary">
            {selectedRows.size.toLocaleString()} selected
          </Typography>
          <Button size="small" variant="text" onClick={clearSelection}>
            Clear selection
          </Button>
          <Button
            size="small"
            variant="outlined"
            startIcon={<Download size={14} />}
            onClick={handleExportSelected}
          >
            {`Export selected (${selectedRows.size.toLocaleString()})`}
          </Button>
        </Box>
      )}

      <CasesList
        cases={cases}
        // `isFetching` stays true for a background refetch (manual Refresh,
        // a new filter, or the next page arriving). The rows already on
        // screen stay put and the list draws a progress bar; only the first
        // load, when there is nothing to show, uses the skeleton.
        isLoading={isLoading && data == null}
        isFetching={isFetching}
        skeletonCount={rowsPerPage}
        detailBasePath={detailBasePath}
        hideSeverityColumn={hideSeverityColumn}
        selectable={canWrite}
        selectedIds={selectedRowIds}
        onToggleRow={toggleRow}
        onToggleAllOnPage={toggleAllOnPage}
        optionalColumns={
          enableColumnCustomization
            ? columnPrefs.visibleColumns.map((c) => c.id as CaseOptionalColumnId)
            : undefined
        }
        columnCustomizer={
          enableColumnCustomization ? (
            <ColumnCustomizerButton
              allColumns={columnPrefs.allColumns}
              isVisible={columnPrefs.isVisible}
              onToggle={columnPrefs.toggleColumn}
              onMove={columnPrefs.moveColumn}
              onReorder={columnPrefs.reorderColumn}
              onReset={columnPrefs.resetToDefault}
              label={`Customise ${entityNoun} columns`}
            />
          ) : undefined
        }
        sortField={sortField}
        onSortFieldChange={handleSortFieldChange}
        sortOrder={sortOrder}
        onSortOrderChange={handleSortOrderChange}
      />

      <TablePagination
        component="div"
        count={paginationCount}
        page={page}
        onPageChange={(_, newPage) => {
          setPage(newPage);
          writePaginationToUrl(newPage, rowsPerPage);
        }}
        rowsPerPage={rowsPerPage}
        onRowsPerPageChange={handleChangeRowsPerPage}
        rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
        labelRowsPerPage={`${entityNoun[0].toUpperCase()}${entityNoun.slice(1)} per page`}
        showFirstButton
        showLastButton
      />
    </Box>
  );
}
