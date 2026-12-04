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

import { useEffect, useState } from "react";
import { useSearchParams } from "react-router";
import { Box, Button, Chip, Collapse, MenuItem, Skeleton, TablePagination, TableSortLabel } from "@mui/material";
import { ChevronDown, X } from "@wso2/oxygen-ui-icons-react";
import { useOverview, useItems } from "@api/hooks";
import type { ScopeBucket, SlaBucket, SlaClock } from "@api/types";
import { DEFAULT_ISSUE_SORT, parseIssueSortField, parseIssueSortOrder, type IssueSortField, type IssueSortOrder } from "@api/issueSort";
import { BackButton } from "@components/BackButton";
import { ErrorState } from "@components/ErrorState";
import { FilterSelect } from "@components/FilterSelect";
import { StaleDataAlert } from "@components/StaleDataAlert";
import { MultiSelectFilter } from "@components/MultiSelectFilter";
import { errorMessage } from "@lib/apiError";
import {
  CLOCK_BUCKETS_KEY,
  ISSUE_LIST_FILTER_KEYS,
  NO_PRIORITY_VALUE,
  priorityOptionsFrom,
  productOptionsFrom,
  SCOPE_BUCKETS,
  useIssueListFilters,
} from "@lib/filters";
import { useReportFetchProgress } from "@lib/fetchProgress";
import { IssueList } from "@components/IssueList";
import { IssueTimelineRow } from "@components/IssueTimelineRow";
import { useBreakpointUp, useRowLayout } from "@lib/layout";
import { bucketLabel, isAckOnly, prettifyStatus, SLA_BUCKETS, SLA_CLOCK_LABEL, tiersWithoutResolution } from "@lib/sla";
import { acrylicSurfaceSx } from "@lib/surfaces";

const ROWS_PER_PAGE_OPTIONS = [10, 20, 50, 100];
const DEFAULT_ROWS_PER_PAGE = 10;

// Resolution is the main subject, so its filter comes first.
const CLOCKS: SlaClock[] = ["resolution", "acknowledgement"];

/** A clock's SLA dropdown options: every bucket, worst to best, named for that clock. */
function slaBucketOptions(clock: SlaClock): { value: SlaBucket; label: string }[] {
  return SLA_BUCKETS.map((b) => ({ value: b, label: bucketLabel(b, clock) }));
}

// The sort choices below lg, where the list has no header row to click.
const SORT_OPTIONS: { field: IssueSortField; order: IssueSortOrder; label: string }[] = [
  { field: "resolutionPercentage", order: "desc", label: "Resolution: most urgent" },
  { field: "resolutionPercentage", order: "asc", label: "Resolution: least urgent" },
  { field: "acknowledgementPercentage", order: "desc", label: "Acknowledgement: most urgent" },
  { field: "created", order: "desc", label: "Newest" },
  { field: "created", order: "asc", label: "Oldest" },
  { field: "updated", order: "desc", label: "Recently updated" },
];
const sortValue = (field: IssueSortField, order: IssueSortOrder) => `${field}:${order}`;

// Buckets with no dropdown equivalent (an SLA bucket always has one) reach the
// API as `bucket`, shown here as a removable scope chip.
const BUCKET_TITLES: Record<ScopeBucket, string> = {
  productSide: "On Product Team side issues",
  untracked: "Untracked / missing priority",
  attention: "Attention set",
};

const SCOPE_CHIP_LABEL: Record<ScopeBucket, string> = {
  productSide: "On Product Team side",
  attention: "Needs attention",
  untracked: "No priority",
};

/** Narrows the URL's free-form `bucket` to a scope bucket, or null for anything else. */
function parseScopeBucket(value: string | null): ScopeBucket | null {
  return (SCOPE_BUCKETS as string[]).includes(value ?? "") ? (value as ScopeBucket) : null;
}

/** The filtered/drill-down issue list page, URL-driven by the five filter dropdowns, bucket, sort/order, and q. */
export default function IssuesPage() {
  const [params, setParams] = useSearchParams();

  const { products, priorities, statuses, acknowledgementBuckets, resolutionBuckets, setFilter } = useIssueListFilters();
  const bucket = parseScopeBucket(params.get("bucket"));
  const sort = parseIssueSortField(params.get("sort"));
  const order = parseIssueSortOrder(params.get("order"));
  // Out-of-range URL values fall back instead of reaching the API: a page size
  // must be one of the options (so limit never exceeds the API's maximum), a
  // page is a non-negative whole number.
  const requestedSize = Number(params.get("pageSize"));
  const rowsPerPage = ROWS_PER_PAGE_OPTIONS.includes(requestedSize) ? requestedSize : DEFAULT_ROWS_PER_PAGE;
  const rawPage = params.get("page") ?? "";
  const page = /^\d{1,9}$/.test(rawPage) ? Number(rawPage) : 0;

  // TablePagination's page is 0-indexed; the URL stores it 1-indexed-minus-1
  // implicitly (0 = unset = page 1) so a bare /issues URL has no ?page=0 noise.
  const setPage = (newPage: number) => {
    const next = new URLSearchParams(params);
    if (newPage > 0) next.set("page", String(newPage));
    else next.delete("page");
    setParams(next, { replace: true });
  };

  const setRowsPerPage = (newRowsPerPage: number) => {
    const next = new URLSearchParams(params);
    if (newRowsPerPage !== DEFAULT_ROWS_PER_PAGE) next.set("pageSize", String(newRowsPerPage));
    else next.delete("pageSize");
    next.delete("page");
    setParams(next, { replace: true });
  };

  // Omits `sort`/`order` from the URL when they're the default, so a
  // never-touched sort stays invisible in a shared/bookmarked link.
  const setSort = (field: IssueSortField, nextOrder: IssueSortOrder) => {
    const next = new URLSearchParams(params);
    if (field === DEFAULT_ISSUE_SORT.field) next.delete("sort");
    else next.set("sort", field);
    if (nextOrder === "desc") next.delete("order");
    else next.set("order", nextOrder);
    next.delete("page");
    setParams(next, { replace: true });
  };

  // Clicking an inactive column sorts by it, descending; clicking the
  // already-active column toggles its direction.
  const handleSortClick = (field: IssueSortField) => {
    if (field === sort) setSort(field, order === "asc" ? "desc" : "asc");
    else setSort(field, "desc");
  };

  const removeScopeChip = () => {
    const next = new URLSearchParams(params);
    next.delete("bucket");
    next.delete("page");
    setParams(next, { replace: true });
  };

  const clearFilters = () => {
    const next = new URLSearchParams(params);
    for (const key of ISSUE_LIST_FILTER_KEYS) next.delete(key);
    next.delete("bucket");
    next.delete("q");
    next.delete("page");
    setParams(next, { replace: true });
  };

  // Unfiltered: this page's own dropdowns own the filter keys, so its option
  // lists must never shrink as the user ticks filters, and this request must
  // stay independent of the header's own (elsewhere-rendered) filtered overview.
  const { data: overview } = useOverview();
  const {
    data,
    isLoading,
    isPlaceholderData,
    isError,
    error,
    errorUpdatedAt,
    refetch,
  } = useItems({
    bucket: bucket ?? undefined,
    products,
    priorities,
    statuses,
    acknowledgementBuckets,
    resolutionBuckets,
    q: params.get("q") ?? undefined,
    sort,
    order,
    limit: rowsPerPage,
    offset: page * rowsPerPage,
  });
  useReportFetchProgress(isPlaceholderData);

  const items = data?.items;
  const total = data?.total ?? 0;

  // A refetch that shrinks the total can leave the current page past the end:
  // move to the last page instead of showing an empty list.
  const lastPage = Math.max(0, Math.ceil(total / rowsPerPage) - 1);
  useEffect(() => {
    if (data && !isPlaceholderData && page > lastPage) {
      const next = new URLSearchParams(params);
      if (lastPage > 0) next.set("page", String(lastPage));
      else next.delete("page");
      setParams(next, { replace: true });
    }
  }, [data, isPlaceholderData, page, lastPage, params, setParams]);

  const productOptions = productOptionsFrom(overview?.options.products);
  const priorityOptions = [...priorityOptionsFrom(overview?.options.priorities), { value: NO_PRIORITY_VALUE, label: "No priority" }];
  const statusOptions = (overview?.options.statuses ?? []).map((s) => ({ value: s.status, label: prettifyStatus(s.status) }));

  const activeFilterCount =
    [products, priorities, statuses, acknowledgementBuckets, resolutionBuckets].filter((vs) => vs.length > 0).length +
    (bucket ? 1 : 0) +
    (params.get("q") ? 1 : 0);
  const noResolution = tiersWithoutResolution(overview?.options.priorities);

  const title = bucket ? BUCKET_TITLES[bucket] : "Open issues";
  const layout = useRowLayout();
  const searching = Boolean(params.get("q"));
  // Below sm the filters collapse behind a button; below lg the sort moves from the column headers to a select.
  const roomy = useBreakpointUp("sm");
  const [filtersOpen, setFiltersOpen] = useState(false);

  const clearFiltersButton = activeFilterCount > 0 && (
    <Button
      variant="outlined"
      size="small"
      onClick={clearFilters}
      startIcon={<X size={14} />}
      sx={{ height: 36, borderColor: "var(--sla-border)", color: "var(--sla-fg2)", textTransform: "none", whiteSpace: "nowrap" }}
    >
      Clear filters ({activeFilterCount})
    </Button>
  );

  return (
    <Box aria-busy={isPlaceholderData}>
      <BackButton />

      {isError && items && (
        <StaleDataAlert key={errorUpdatedAt} message={errorMessage(error, "Failed to refresh the issue list")} />
      )}

      <Box sx={{ mb: 2, mt: "18px" }}>
        <Box component="h1" sx={{ m: 0, fontSize: 22, fontWeight: 600, lineHeight: 1.2, letterSpacing: "-0.01em" }}>{title}</Box>
        <Box sx={{ mt: 0.75, fontSize: 13, color: "var(--sla-fg3)" }}>
          <Box component="b" sx={{ fontWeight: 600, color: "var(--sla-fg2)", fontFamily: "var(--font-mono)" }}>
            {total}
          </Box>{" "}
          matching open {total === 1 ? "issue" : "issues"} · open an issue on GitHub from its number
        </Box>
      </Box>

      {bucket && (
        <Box sx={{ mb: 1.5 }}>
          <Chip
            label={SCOPE_CHIP_LABEL[bucket]}
            size="small"
            onDelete={removeScopeChip}
            sx={{ borderRadius: "8px", bgcolor: "var(--sla-surface-muted)", color: "var(--sla-fg2)", border: "1px solid var(--sla-border)" }}
          />
        </Box>
      )}

      {/* Below sm: the Filters toggle, with the sort select beside it (below lg); Clear filters stays visible while collapsed. */}
      {(!roomy || layout === "stacked") && (
        <Box sx={{ mb: 1.25, display: "flex", flexWrap: "wrap", alignItems: "center", gap: 1.25 }}>
          {!roomy && (
            <Button
              variant="outlined"
              size="small"
              onClick={() => setFiltersOpen((o) => !o)}
              aria-expanded={filtersOpen}
              aria-controls="issue-filters"
              endIcon={<ChevronDown size={14} style={{ transform: filtersOpen ? "rotate(180deg)" : undefined }} />}
              sx={{ height: 40, borderColor: "var(--sla-border)", color: "var(--sla-fg2)", textTransform: "none", whiteSpace: "nowrap" }}
            >
              {activeFilterCount > 0 ? `Filters (${activeFilterCount})` : "Filters"}
            </Button>
          )}
          {layout === "stacked" && (
            <FilterSelect
              label="Sort"
              value={sortValue(sort, order)}
              onChange={(v) => {
                const chosen = SORT_OPTIONS.find((o) => sortValue(o.field, o.order) === v);
                if (chosen) setSort(chosen.field, chosen.order);
              }}
            >
              {SORT_OPTIONS.map((o) => (
                <MenuItem key={sortValue(o.field, o.order)} value={sortValue(o.field, o.order)}>
                  {o.label}
                </MenuItem>
              ))}
            </FilterSelect>
          )}
          {!roomy && clearFiltersButton}
        </Box>
      )}

      {/* Filter row */}
      <Collapse in={roomy || filtersOpen} id="issue-filters">
        <Box sx={{ mb: 2, display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(180px, 1fr))", gap: 1.25, alignItems: "end" }}>
          <MultiSelectFilter id="filter-products" label="Product" values={products} options={productOptions} onChange={(v) => setFilter("products", v)} />
          <MultiSelectFilter id="filter-priorities" label="Priority" values={priorities} options={priorityOptions} onChange={(v) => setFilter("priorities", v)} />
          <MultiSelectFilter id="filter-statuses" label="Status" values={statuses} options={statusOptions} onChange={(v) => setFilter("statuses", v)} />
          {CLOCKS.map((clock) => (
            <MultiSelectFilter
              key={clock}
              id={`filter-${clock}Buckets`}
              label={`${SLA_CLOCK_LABEL[clock]} SLA`}
              values={clock === "acknowledgement" ? acknowledgementBuckets : resolutionBuckets}
              options={slaBucketOptions(clock)}
              onChange={(v) => setFilter(CLOCK_BUCKETS_KEY[clock], v)}
            />
          ))}
          {roomy && clearFiltersButton}
        </Box>
      </Collapse>

      {/* Table */}
      <Box sx={{ ...acrylicSurfaceSx, overflow: "hidden", borderRadius: "16px", border: "1px solid var(--sla-border)", boxShadow: "0 1px 2px rgba(17,24,39,.04)" }}>
        <IssueList
          label="Open issues"
          variant="full"
          header={
            <>
              <span role="columnheader">Issue</span>
              <SortHeaderCell label="Resolution" field="resolutionPercentage" sort={sort} order={order} onSort={handleSortClick} />
              <SortHeaderCell label="Acknowledgement" field="acknowledgementPercentage" sort={sort} order={order} onSort={handleSortClick} />
              <span role="columnheader">Priority</span>
              <span role="columnheader">Product</span>
              <span role="columnheader">Status</span>
              <SortHeaderCell label="Created" field="created" sort={sort} order={order} onSort={handleSortClick} />
              <SortHeaderCell label="Updated" field="updated" sort={sort} order={order} onSort={handleSortClick} />
            </>
          }
        >
          {items?.map((item) => <IssueTimelineRow key={item.id} item={item} variant="full" ackOnly={isAckOnly(item, noResolution)} />)}
        </IssueList>

        {isError && !items ? (
          <ErrorState message={errorMessage(error, "Failed to load issues")} onRetry={() => void refetch()} />
        ) : isLoading ? (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1, p: 2 }}>
            {Array.from({ length: rowsPerPage }).map((_, i) => (
              <Skeleton key={i} variant="rounded" sx={{ height: 36, width: "100%" }} />
            ))}
          </Box>
        ) : (items?.length ?? 0) === 0 ? (
          <Box sx={{ display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center", gap: 1.25, px: 2.5, py: 6 }}>
            <Box component="span" sx={{ fontSize: 14, fontWeight: 600, color: "var(--sla-fg2)" }}>{searching ? "No issues match these filters or search." : "No issues match these filters"}</Box>
            {activeFilterCount > 0 && (
              <Button
                variant="outlined"
                size="small"
                onClick={clearFilters}
                sx={{ borderColor: "var(--sla-border)", color: "var(--sla-fg2)", textTransform: "none" }}
              >
                Clear filters
              </Button>
            )}
          </Box>
        ) : null}

        {total > 0 && (
          <TablePagination
            component="div"
            count={total}
            page={page}
            onPageChange={(_, newPage) => setPage(newPage)}
            rowsPerPage={rowsPerPage}
            onRowsPerPageChange={(e) => setRowsPerPage(Number(e.target.value))}
            rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
            showFirstButton={roomy}
            showLastButton={roomy}
            labelRowsPerPage={roomy ? "Rows per page:" : "Rows"}
            sx={{
              borderTop: "1px solid var(--sla-border-soft)",
              "& .MuiTablePagination-toolbar": { flexWrap: "wrap", justifyContent: "flex-end" },
            }}
          />
        )}
      </Box>

      <Box sx={{ mt: 3, textAlign: "center", fontSize: 11.5, color: "var(--sla-no-sla)" }}>
        Read-only · issues open in GitHub in a new tab · Closed issues excluded
      </Box>
    </Box>
  );
}

/**
 * One clickable, sortable column header. The active column shows its arrow
 * fixed in the current direction; an inactive column shows MUI's default
 * hover-only arrow, pointing descending (what clicking it would do first).
 */
function SortHeaderCell({
  label,
  field,
  sort,
  order,
  onSort,
}: {
  label: string;
  field: IssueSortField;
  sort: IssueSortField;
  order: IssueSortOrder;
  onSort: (field: IssueSortField) => void;
}) {
  const active = field === sort;
  return (
    <Box
      component="span"
      role="columnheader"
      aria-sort={active ? (order === "asc" ? "ascending" : "descending") : "none"}
      sx={{ display: "flex", justifyContent: "flex-start" }}
    >
      <TableSortLabel
        active={active}
        direction={active ? order : "desc"}
        onClick={() => onSort(field)}
        sx={{
          color: "inherit",
          "&:hover": { color: "var(--sla-fg2)" },
          "&.Mui-active": { color: "var(--sla-fg)" },
          "& .MuiTableSortLabel-icon": { color: "inherit" },
        }}
      >
        {label}
      </TableSortLabel>
    </Box>
  );
}
