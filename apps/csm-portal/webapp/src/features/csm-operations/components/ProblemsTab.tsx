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

import {
  Box,
  Button,
  Chip,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import { useCallback, useMemo, useState, type ChangeEvent, type JSX } from "react";
import { useLocation, useSearchParams } from "react-router";
import { useCurrentUser } from "@context/current-user/CurrentUserContext";
import { useNavTransition } from "@hooks/useNavTransition";
import QueryErrorState from "@components/QueryErrorState";
import { getColumnPreferencesUserKey } from "@hooks/useColumnPreferences";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import { useFilterBarCollapsed } from "@hooks/useFilterBarCollapsed";
import { useIdTokenClaims } from "@hooks/useIdTokenClaims";
import { useSearchProblems } from "@features/csm-operations/api/useSearchProblems";
import {
  buildProblemSearchFilters,
  DEFAULT_PROBLEM_FILTERS,
  problemStateColor,
  problemStateLabel,
  type ProblemFilters,
} from "@features/csm-operations/utils/problems";
import {
  PROBLEM_FILTER_PARAM_KEYS,
  readProblemFiltersFromUrl,
  writeProblemFiltersToUrl,
} from "@features/csm-operations/utils/problemsFiltersUrl";
import ProblemsFilterBar from "@features/csm-operations/components/ProblemsFilterBar";
import RefreshButton from "@components/RefreshButton";

const DEFAULT_ROWS_PER_PAGE = 20;
const ROWS_PER_PAGE_OPTIONS = [10, 20, 50];

/**
 * Problems listing for the Operations → Problem management tab. Searches
 * `POST /problems/search` with server-side pagination, free-text search, and
 * a state filter. Filter state lives in the URL (tab-prefixed `prob...`
 * params) rather than local state, so a plain tab switch doesn't reset it and
 * a filtered list can be bookmarked or shared — same pattern as the
 * Incidents/Change Requests tabs.
 */
export default function ProblemsTab(): JSX.Element {
  const navigate = useNavTransition();
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const filters = useMemo<ProblemFilters>(
    () => readProblemFiltersFromUrl(searchParams),
    [searchParams],
  );
  const currentUserEmail = useIdTokenClaims()?.email;
  const currentUserId = useCurrentUser().user?.id;
  const [isFiltersOpen, setIsFiltersOpen] = useFilterBarCollapsed(
    "problems",
    getColumnPreferencesUserKey({ id: currentUserId, email: currentUserEmail }),
    true,
  );
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(DEFAULT_ROWS_PER_PAGE);
  const debouncedSearch = useDebouncedValue(filters.search.trim(), 300);

  const payload = useMemo(
    () => ({
      filters: buildProblemSearchFilters(filters, debouncedSearch),
      pagination: { offset: page * rowsPerPage, limit: rowsPerPage },
    }),
    [filters, debouncedSearch, page, rowsPerPage],
  );

  const { data, isLoading, isError, error, isFetching, refetch, dataUpdatedAt } =
    useSearchProblems(payload);

  const problems = data?.problems ?? [];
  // Names for the Service filter's selected ids, read from the rows on screen:
  // a restored selection (page load from a shared link) has only ids, and the
  // results are of those services.
  const serviceLabels = useMemo(
    () =>
      Object.fromEntries(
        (data?.problems ?? []).flatMap((p) =>
          p.service?.id && p.service.name ? [[p.service.id, p.service.name]] : [],
        ),
      ),
    [data?.problems],
  );
  const total = data?.total ?? 0;

  const setFilters = useCallback(
    (next: ProblemFilters) => {
      setPage(0);
      // Preserve any non-filter params (e.g. the active operations tab) and
      // any other tab's own filter params (e.g. the incidents tab's), rather
      // than resetting the whole query string.
      const merged = new URLSearchParams(searchParams);
      PROBLEM_FILTER_PARAM_KEYS.forEach((k) => merged.delete(k));
      writeProblemFiltersToUrl(next).forEach((v, k) => merged.set(k, v));
      // `replace: true` so switching tabs / paging doesn't spam browser
      // history — same rationale as the shared cases list view.
      setSearchParams(merged, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  const handleFiltersChange = (next: ProblemFilters): void => {
    setFilters(next);
  };

  const handleReset = (): void => {
    setFilters(DEFAULT_PROBLEM_FILTERS);
  };

  const handleChangeRowsPerPage = (e: ChangeEvent<HTMLInputElement>): void => {
    setRowsPerPage(parseInt(e.target.value, 10));
    setPage(0);
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Box sx={{ display: "flex", justifyContent: "flex-end", alignItems: "center", gap: 1 }}>
        <RefreshButton
          onRefresh={() => void refetch()}
          isFetching={isFetching}
          updatedAt={dataUpdatedAt}
          label="Refresh problems"
        />
        <Button
          variant="contained"
          color="primary"
          size="small"
          startIcon={<Plus size={16} />}
          onClick={() => navigate("/operations/problems/new")}
        >
          Create problem
        </Button>
      </Box>

      <ProblemsFilterBar
        serviceLabels={serviceLabels}
        filters={filters}
        onChange={handleFiltersChange}
        onReset={handleReset}
        isFiltersOpen={isFiltersOpen}
        onFiltersToggle={() => setIsFiltersOpen(!isFiltersOpen)}
      />

      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer>
          <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
            <TableHead>
              <TableRow sx={{ bgcolor: "action.hover" }}>
                <TableCell>Number</TableCell>
                <TableCell>Subject</TableCell>
                <TableCell>State</TableCell>
                <TableCell>Service</TableCell>
                <TableCell>Assignment group</TableCell>
                <TableCell>Assigned to</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {isLoading || isFetching ? (
                Array.from({ length: rowsPerPage }).map((_, i) => (
                  <TableRow key={i}>
                    <TableCell><Skeleton variant="rounded" width="80%" height={18} /></TableCell>
                    <TableCell><Skeleton variant="rounded" width="90%" height={18} /></TableCell>
                    <TableCell><Skeleton variant="rounded" width={90} height={22} /></TableCell>
                    <TableCell><Skeleton variant="rounded" width="70%" height={18} /></TableCell>
                    <TableCell><Skeleton variant="rounded" width="70%" height={18} /></TableCell>
                    <TableCell><Skeleton variant="rounded" width="70%" height={18} /></TableCell>
                  </TableRow>
                ))
              ) : isError ? (
                <TableRow>
                  <TableCell colSpan={6} align="center">
                    <QueryErrorState
                      message={error instanceof Error && error.message.trim() ? error.message : "Failed to load problems."}
                      error={error}
                    />
                  </TableCell>
                </TableRow>
              ) : problems.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={6} align="center" sx={{ py: 4 }}>
                    <Typography variant="body2" color="text.secondary">
                      No problems found.
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                problems.map((problem) => {
                  const detailPath = `/operations/problems/${problem.id}`;
                  // `parentState` nests this tab's OWN inherited state (e.g.
                  // `{ from: <dashboard> }`) so the detail page's Back can
                  // restore it — otherwise Operations loses its own Back.
                  const detailState = {
                    from: `${location.pathname}${location.search}`,
                    parentState: location.state ?? null,
                  };
                  return (
                  <TableRow
                    key={problem.id}
                    hover
                    onClick={() => navigate(detailPath, { state: detailState })}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        navigate(detailPath, { state: detailState });
                      }
                    }}
                    tabIndex={0}
                    aria-label={`View problem ${problem.number || problem.id}`}
                    sx={{ cursor: "pointer" }}
                  >
                    <TableCell>{problem.number || "—"}</TableCell>
                    <TableCell sx={{ maxWidth: 480 }}>
                      <Typography variant="body2" noWrap title={problem.subject ?? undefined}>
                        {problem.subject || "—"}
                      </Typography>
                    </TableCell>
                    <TableCell>
                      {problem.state ? (
                        <Chip
                          size="small"
                          variant="outlined"
                          color={problemStateColor(problem.state)}
                          label={problemStateLabel(problem.state)}
                        />
                      ) : (
                        "—"
                      )}
                    </TableCell>
                    <TableCell sx={{ maxWidth: 240 }}>{problem.service?.name || "—"}</TableCell>
                    <TableCell>{problem.assignmentGroup?.name || "—"}</TableCell>
                    <TableCell>{problem.assignedTo?.name || "—"}</TableCell>
                  </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </TableContainer>
        <TablePagination
          component="div"
          count={total}
          page={page}
          onPageChange={(_: unknown, newPage: number) => setPage(newPage)}
          rowsPerPage={rowsPerPage}
          onRowsPerPageChange={handleChangeRowsPerPage}
          rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
          labelDisplayedRows={({ from, to, count }) => `Showing ${from}–${to} of ${count}`}
          showFirstButton
          showLastButton
        />
      </Box>
    </Box>
  );
}
