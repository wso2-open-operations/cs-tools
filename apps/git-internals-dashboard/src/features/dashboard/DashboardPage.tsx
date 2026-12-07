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

import { useNavigate, useSearchParams } from "react-router";
import { Box, Skeleton } from "@mui/material";
import { useOverview } from "@api/hooks";
import type { ItemBucket, SlaClock } from "@api/types";
import { ErrorState } from "@components/ErrorState";
import { StaleDataAlert } from "@components/StaleDataAlert";
import { errorMessage } from "@lib/apiError";
import { useReportFetchProgress } from "@lib/fetchProgress";
import {
  CLOCK_BUCKETS_KEY,
  productFilterValue,
  SCOPE_BUCKETS,
  toFilterList,
  useClock,
  useGlobalFilters,
} from "@lib/filters";
import { makeTierColorOf, NEUTRAL_TIER_COLOR, NO_PRIORITY_LABEL } from "@lib/palette";
import { AcknowledgementStrip } from "@components/AcknowledgementStrip";
import { HeroCard } from "@components/HeroCard";
import { ProductTable } from "@components/ProductTable";
import { PriorityStateMatrix } from "@components/PriorityStateMatrix";
import { TimeseriesChart } from "@components/TimeseriesChart";
import { VolumePanel } from "@components/VolumePanel";
import { AttentionSet } from "@components/AttentionSet";
import { acrylicSurfaceSx } from "@lib/surfaces";

const CLOCKS: SlaClock[] = ["acknowledgement", "resolution"];

interface DrillOptions {
  bucket?: ItemBucket;
  clock?: SlaClock;
  /** A `products` filter value; undefined inherits the current filter, null clears it. */
  product?: string | null;
  /** A `priorities` filter value; undefined inherits the current filter, null clears it. */
  priority?: string | null;
}

// product/priority are global filters: a string sets, null clears, undefined
// inherits the current filter.
//
// An SLA bucket maps onto the items page's per-clock SLA dropdown
// (acknowledgementBuckets / resolutionBuckets) as a ticked option, which is
// exact. A bucket with no dropdown equivalent (productSide, attention,
// untracked) is carried across as `bucket`, which the items page then shows as
// a removable scope chip.
function buildDrillUrl(opts: DrillOptions, currentSearch: string): string {
  const base = new URLSearchParams(currentSearch);
  const next = new URLSearchParams();
  const resolve = (key: "products" | "priorities", value: string | null | undefined) => {
    const v = value === undefined ? base.get(key) : value;
    if (v) next.set(key, v);
  };
  resolve("products", opts.product);
  resolve("priorities", opts.priority);

  if (opts.bucket !== undefined) {
    if ((SCOPE_BUCKETS as ItemBucket[]).includes(opts.bucket)) next.set("bucket", opts.bucket);
    else if (opts.clock) next.append(CLOCK_BUCKETS_KEY[opts.clock], opts.bucket);
  }
  const search = next.toString();
  return search ? `/issues?${search}` : "/issues";
}

/** The SLA overview page: hero metrics, per-product/priority breakdowns, trends, and volume. */
export default function DashboardPage() {
  const [params] = useSearchParams();
  const navigate = useNavigate();

  const { product, priority, setFilter } = useGlobalFilters();
  const [clock, setClock] = useClock();

  const { data: overview, isLoading, isPlaceholderData, isError, error, errorUpdatedAt, refetch } = useOverview({
    products: toFilterList(product),
    priorities: toFilterList(priority),
  });
  useReportFetchProgress(isPlaceholderData);

  // Navigates to /issues, pre-filtered to the bucket plus any product/priority override.
  const drill = (opts: DrillOptions = {}) => {
    void navigate(buildDrillUrl(opts, params.toString()));
  };

  if (isError && !overview) {
    return <ErrorState message={errorMessage(error, "Failed to load the dashboard")} onRetry={() => void refetch()} />;
  }

  if (isLoading || !overview) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 3 }}>
        {/* Hero: three tiles, then the acknowledgement strip */}
        <Box sx={{ display: "grid", gap: "18px", gridTemplateColumns: { lg: "repeat(3, 1fr)" } }}>
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} variant="rounded" sx={{ height: 104, borderRadius: "16px" }} />
          ))}
        </Box>
        <Skeleton variant="rounded" sx={{ height: 40, borderRadius: "12px" }} />

        {/* Needs attention */}
        <Skeleton variant="rounded" sx={{ height: 420, borderRadius: "16px" }} />

        {/* Priority × SLA-state matrix + trend chart */}
        <Box sx={{ display: "grid", gap: "18px", gridTemplateColumns: { lg: ".92fr 1.08fr" } }}>
          <Skeleton variant="rounded" sx={{ height: 300, borderRadius: "16px" }} />
          <Skeleton variant="rounded" sx={{ height: 300, borderRadius: "16px" }} />
        </Box>

        {/* Product breakdown */}
        <Skeleton variant="rounded" sx={{ height: 160, borderRadius: "16px" }} />

        {/* New-issue volume */}
        <Skeleton variant="rounded" sx={{ height: 340, borderRadius: "16px" }} />
      </Box>
    );
  }

  const tiers = overview.options.priorities;
  const colorOf = makeTierColorOf(tiers);
  // byProduct has every product (the server applies only the priority filter), so
  // with a product selected the strip's on-track/paused sum only that product's row.
  const ackRows = product ? overview.byProduct.filter((row) => productFilterValue(row) === product) : overview.byProduct;
  const allClear = CLOCKS.every((c) => overview.hero.violated[c].n + overview.hero.atRisk[c].n === 0);
  const volMax = Math.max(1, ...overview.volume.flatMap((v) => v.weeks.map((w) => w.total)));
  const hasUnprioritisedVolume = overview.volume.some((v) => v.weeks.some((w) => w.byPriority.some((b) => b.priority == null && b.n > 0)));
  const volumeLegend = [
    ...tiers.map((t) => ({ key: t.priority, label: t.priority, color: colorOf(t.priority) })),
    ...(hasUnprioritisedVolume ? [{ key: "none", label: NO_PRIORITY_LABEL, color: NEUTRAL_TIER_COLOR }] : []),
  ];

  return (
    <Box aria-busy={isPlaceholderData}>
      {isError && overview && (
        <StaleDataAlert key={errorUpdatedAt} message={errorMessage(error, "Failed to refresh the dashboard")} />
      )}

      {/* All-clear banner */}
      {allClear && (
        <Box sx={{ mb: "22px", display: "flex", alignItems: "center", gap: 1.5, borderRadius: "12px", border: "1px solid color-mix(in srgb, var(--sla-ok) 35%, transparent)", bgcolor: "var(--sla-ok-tint)", px: "18px", py: 1.75 }}>
          <Box component="span" sx={{ display: "flex", height: 26, width: 26, alignItems: "center", justifyContent: "center", borderRadius: "50%", bgcolor: "var(--sla-ok)", fontSize: 15, fontWeight: 700, color: "var(--sla-ok-contrast-text)" }}>✓</Box>
          <Box>
            <Box sx={{ fontSize: 14, fontWeight: 600, color: "var(--sla-ok)" }}>Violated and at risk are at zero.</Box>
            <Box sx={{ fontSize: 12.5, color: "var(--sla-ok)" }}>
              Product team is within SLA across every area{product || priority ? " for the selected filters" : ""} — no violated or at-risk issues on either clock right now.
            </Box>
          </Box>
        </Box>
      )}

      {/* Hero: Resolution is the main subject; the product side is the third tile */}
      <Box component="section" aria-label="Resolution SLA" sx={{ mb: "14px", display: "grid", gap: { xs: 1, sm: 1.75 }, gridTemplateColumns: "repeat(3, minmax(0, 1fr))" }}>
        <HeroCard
          label="Resolution SLA violated"
          drillTitle="View violated resolution issues"
          n={overview.hero.violated.resolution.n}
          delta={overview.hero.violated.resolution.delta}
          spark={overview.hero.violated.resolution.spark}
          accent="var(--sla-violated)"
          onClick={() => drill({ bucket: "violated", clock: "resolution" })}
        />
        <HeroCard
          label="Resolution SLA at risk"
          drillTitle="View at risk resolution issues"
          n={overview.hero.atRisk.resolution.n}
          delta={overview.hero.atRisk.resolution.delta}
          spark={overview.hero.atRisk.resolution.spark}
          accent="var(--sla-at-risk)"
          onClick={() => drill({ bucket: "atRisk", clock: "resolution" })}
        />
        <HeroCard
          label="On Product Team side"
          drillTitle="View On Product Team side issues"
          n={overview.hero.productSide.n}
          delta={overview.hero.productSide.delta}
          spark={overview.hero.productSide.spark}
          accent="var(--sla-primary)"
          neutralDelta
          onClick={() => drill({ bucket: "productSide" })}
        />
      </Box>

      {/* Acknowledgement: a secondary signal */}
      <Box sx={{ mb: "18px" }}>
        <AcknowledgementStrip
          overdue={overview.hero.violated.acknowledgement.n}
          dueSoon={overview.hero.atRisk.acknowledgement.n}
          onTrack={ackRows.reduce((sum, row) => sum + row.sla.acknowledgement.onTrack, 0)}
          paused={ackRows.reduce((sum, row) => sum + row.sla.acknowledgement.paused, 0)}
          onDrill={(bucket) => drill({ bucket, clock: "acknowledgement" })}
        />
      </Box>

      {/* Needs attention */}
      <Box component="section" sx={{ mb: "22px" }}>
        <AttentionSet tiers={tiers} products={toFilterList(product)} priorities={toFilterList(priority)} />
      </Box>

      {/* Matrix + trend. The matrix is by design not narrowed by the header
          Priority filter, so its drills do not apply it either (priority:
          null clears it); the header Product filter narrows it, so that one
          is carried. */}
      <Box component="section" sx={{ mb: "22px", display: "grid", gap: "18px", gridTemplateColumns: { lg: ".92fr 1.08fr" } }}>
        <PriorityStateMatrix
          tiers={tiers}
          rows={overview.byPriority}
          colorOf={colorOf}
          activePriority={priority}
          onDrill={(bucket, pValue) => drill({ bucket, clock: "resolution", priority: pValue ?? null })}
          onAckDrill={(bucket, pValue) => drill({ bucket, clock: "acknowledgement", priority: pValue })}
        />
        <TimeseriesChart
          products={toFilterList(product)}
          clock={clock}
          onClockChange={setClock}
          colorOf={colorOf}
          activePriority={priority}
          onPriorityFilter={(value) => setFilter("priorities", value)}
        />
      </Box>

      {/* Product breakdown */}
      <Box component="section" sx={{ mb: "22px" }}>
        <ProductTable
          products={overview.byProduct}
          activeProduct={product}
          onFocus={(value) => setFilter("products", product === value ? "" : value)}
          onDrill={(value, target) => drill({ product: value, ...target })}
        />
      </Box>

      {/* New-issue volume */}
      {overview.volume.length > 0 && (
        <Box component="section" aria-label="New-issue volume" sx={{ ...acrylicSurfaceSx, mb: "22px", borderRadius: "16px", border: "1px solid var(--sla-border)", px: "22px", py: 2.5, boxShadow: "0 1px 2px rgba(17,24,39,.04)" }}>
          <Box component="h2" sx={{ m: 0, fontSize: 15, fontWeight: 600, lineHeight: 1.2, letterSpacing: "-0.01em" }}>New-issue volume</Box>
          <Box sx={{ mb: "18px", mt: 0.25, fontSize: 12.5, color: "var(--sla-fg3)" }}>Issues created per week (last 12 weeks)</Box>
          <Box sx={{ display: "grid", gap: "18px", gridTemplateColumns: { md: "repeat(3, 1fr)" } }}>
            {overview.volume.map((v) => {
              const value = productFilterValue(v);
              return (
                <VolumePanel
                  key={`${v.owner}/${v.repository}`}
                  item={v}
                  tiers={tiers}
                  colorOf={colorOf}
                  maxWeek={volMax}
                  active={product === value}
                  onFilter={() => setFilter("products", product === value ? "" : value)}
                />
              );
            })}
          </Box>
          <Box role="list" aria-label="Volume legend" sx={{ mt: 2, display: "flex", flexWrap: "wrap", gap: 2, borderTop: "1px solid var(--sla-border-soft)", pt: 1.75, fontSize: 12, color: "var(--sla-fg2)" }}>
            {volumeLegend.map((l) => (
              <Box key={l.key} role="listitem" component="span" sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
                <Box component="span" sx={{ height: 10, width: 10, borderRadius: "2px", bgcolor: l.color }} />
                {l.label}
              </Box>
            ))}
          </Box>
        </Box>
      )}

      {/* Footer */}
      <Box sx={{ mt: 3, textAlign: "center", fontSize: 11.5, color: "var(--sla-no-sla)" }}>
        Read-only monitoring surface · Closed issues excluded from counts and trend · Violated and at-risk are counted per SLA clock and may overlap
      </Box>
    </Box>
  );
}
