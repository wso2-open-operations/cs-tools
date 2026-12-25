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

// Ported from apps/support-portal-lite/webapp's UsageMetricsPage (itself
// via one-wso2, from SupportPortalLite's UsageMetricsDashboard.tsx). UI/JSX
// unchanged; data layer rewritten onto useUsageMetricsApi.ts (see that
// file's header comment for why it reproduces usePostApi/useParallelPostApi's
// exact call shape rather than going through React Query directly — this
// page's debounced/paginated/multi-parallel-fetch logic doesn't fit a
// declarative queryFn). Route-level audience gating is csmNavItems.ts's
// canViewUsageMetrics `requires` entry (FeatureRouteGuard); canViewUsageMetrics
// below (now from usePortalAccess, the normal portal-wide permission hook —
// this no longer has a bespoke permission provider of its own) is this
// page's own in-content check.
import { useEffect, useMemo, useState, type JSX, type SyntheticEvent } from "react";
import {
  Box,
  Typography,
  TextField,
  Button,
  Paper,
  Tabs,
  Tab,
  Alert,
  LinearProgress,
} from "@wso2/oxygen-ui";
import { LockIcon, CalendarIcon } from "@wso2/oxygen-ui-icons-react";
import { useSearchParams } from "react-router";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { readUsageMetricsProject } from "@features/csm-usage-metrics/utils/usageMetricsLink";
import { usePostApi, useParallelPostApi } from "@features/csm-usage-metrics/api/useUsageMetricsApi";
import { type StatSummary, fmtNumber, computeStats, extractVersion } from "@features/csm-usage-metrics/utils/formatters";
import { UsageProjectSelect } from "@features/csm-usage-metrics/components/UsageProjectSelect";
import { ProductBreakdownRow, type ProductBreakdownRowProps } from "@features/csm-usage-metrics/components/ProductBreakdownRow";
import { METRIC_CHART_CONFIG } from "@features/csm-usage-metrics/utils/usageMetricsProductClassifier";
import type {
  SnInstancesResponse,
  DeploymentsSearchResponse,
  DeploymentItem,
  DeployedProductsSearchResponse,
  SnDeployedProductMetricsResponse,
  SnDeployedProductUsageCountsResponse,
} from "@features/csm-usage-metrics/api/usageMetricsTypes";

type TimeRange = "1M" | "3M" | "6M" | "12M" | "Custom";

const KNOWN_METRIC_KEY_ORDER = Object.keys(METRIC_CHART_CONFIG);

const RANGE_DAYS: Record<Exclude<TimeRange, "Custom">, number> = {
  "1M": 30,
  "3M": 90,
  "6M": 180,
  "12M": 365,
};

// Must stay in sync with MAX_METRICS_DATE_RANGE_DAYS in the SupportPortalLite backend's
// modules/operations/operations.bal.
const MAX_RANGE_DAYS = 366;

// Paths below are relative to CSM_PORTAL_BACKEND_BASE_URL, the same backend
// every other page in this app calls — useBackendApi() resolves them
// against it. (The source app's usage-metrics calls went through
// splBackendUrl, a full separate origin; this app has no such split.)

function todayStr(): string {
  return new Date().toISOString().split("T")[0];
}
function daysAgoStr(n: number): string {
  return new Date(Date.now() - n * 86_400_000).toISOString().split("T")[0];
}
const MIN_ALLOWED_DATE = daysAgoStr(MAX_RANGE_DAYS);

export default function UsageMetricsPage(): JSX.Element {
  const { canViewUsageMetrics } = usePortalAccess();

  // A link from a dashboard's project list (?projectId=&projectName=) opens this
  // page with that project already selected; a malformed id is ignored.
  const [searchParams] = useSearchParams();
  const linkedProject = useMemo(() => readUsageMetricsProject(searchParams), [searchParams]);
  const [selectedProjectId, setSelectedProjectId] = useState(linkedProject?.id ?? "");
  const [selectedProjectLabel, setSelectedProjectLabel] = useState(linkedProject?.label ?? "");

  // The page stays mounted when another project's link is followed from it, so
  // a changed link selects that project too.
  const linkedProjectId = linkedProject?.id;
  const linkedProjectLabel = linkedProject?.label;
  useEffect(() => {
    if (!linkedProjectId) return;
    setSelectedProjectId(linkedProjectId);
    setSelectedProjectLabel(linkedProjectLabel ?? linkedProjectId);
  }, [linkedProjectId, linkedProjectLabel]);
  const [activeEnv, setActiveEnv] = useState("");
  const [expandedProductIds, setExpandedProductIds] = useState<Set<string>>(new Set());
  const [timeRange, setTimeRange] = useState<TimeRange>("1M");
  const [customFrom, setCustomFrom] = useState(daysAgoStr(30));
  const [customTo, setCustomTo] = useState(todayStr());
  const [pendingFrom, setPendingFrom] = useState(daysAgoStr(30));
  const [pendingTo, setPendingTo] = useState(todayStr());

  const dateFrom = timeRange === "Custom" ? customFrom : daysAgoStr(RANGE_DAYS[timeRange as Exclude<TimeRange, "Custom">]);
  const dateTo = timeRange === "Custom" ? customTo : todayStr();

  const activeDepId = activeEnv || undefined;

  const { data: deploymentsData, loading: deploymentsLoading, postApiData: fetchDeployments } = usePostApi<DeploymentsSearchResponse>();

  const { data: deployedProductsData, loading: deployedProductsLoading, postApiData: fetchDeployedProducts } =
    usePostApi<DeployedProductsSearchResponse>();

  const deployments = useMemo(() => (deploymentsData?.deployments ?? []).filter((d) => d.deployedProductCount > 0), [deploymentsData]);

  const {
    dataMap: prodInstances,
    loading: prodInstancesLoading,
    postAll: fetchProdInstances,
    clearAll: clearProdInstances,
  } = useParallelPostApi<SnInstancesResponse>();

  const { dataMap: prodMetricsStats, loading: prodMetricsStatsLoading, postAll: fetchProdMetricsStats } =
    useParallelPostApi<SnDeployedProductMetricsResponse>();

  const { dataMap: prodUsagesStats, loading: prodUsagesStatsLoading, postAll: fetchProdUsagesStats } =
    useParallelPostApi<SnDeployedProductUsageCountsResponse>();

  useEffect(() => {
    if (!selectedProjectId) return;
    fetchDeployments({ filters: { projectIds: [selectedProjectId] }, pagination: { offset: 0, limit: 50 } }, "/usage-metrics/deployments/search");
    setActiveEnv("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedProjectId]);

  useEffect(() => {
    const deps = deployments;
    if (deps.length === 0) return;
    const isProduction = (d: DeploymentItem) => (d.type?.label ?? "").toLowerCase() === "production" || (d.name ?? "").toLowerCase() === "production";
    const target = deps.find(isProduction) ?? deps[0];
    setActiveEnv((prev) => (prev && deps.some((d) => d.id === prev) ? prev : target.id));
  }, [deployments]);

  useEffect(() => {
    if (!selectedProjectId || !deploymentsData) return;
    const deps = deployments;
    if (deps.length === 0) return;

    const currentEnv = deps.some((d) => d.id === activeEnv) ? activeEnv : deps[0].id;
    if (currentEnv !== activeEnv) setActiveEnv(currentEnv);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedProjectId, deployments, dateFrom, dateTo]);

  useEffect(() => {
    clearProdInstances();
    setExpandedProductIds(new Set());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeDepId]);

  useEffect(() => {
    if (expandedProductIds.size === 0) return;
    const ids = Array.from(expandedProductIds);
    fetchProdInstances(
      ids.map((id) => ({
        id,
        payload: {
          filters: { deployedProductIds: [id], startDate: dateFrom, endDate: dateTo },
          pagination: { offset: 0, limit: 50 },
        },
      })),
      "/usage-metrics/instances/search",
      false,
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dateFrom, dateTo]);

  useEffect(() => {
    if (!activeDepId) return;
    fetchDeployedProducts({ filters: { deploymentIds: [activeDepId] }, pagination: { offset: 0, limit: 50 } }, "/usage-metrics/deployed-products/search");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeDepId]);

  useEffect(() => {
    if (!activeDepId) return;
    const allProducts = deployedProductsData?.deployedProducts ?? [];
    const productsForActiveDep = allProducts.filter((p) => p.deployment?.id === activeDepId);
    if (productsForActiveDep.length === 0) return;
    const productIds = productsForActiveDep.map((p) => p.id);

    const payload = { deploymentId: activeDepId, startDate: dateFrom, endDate: dateTo };
    fetchProdMetricsStats(
      productIds.map((id) => ({ id, payload })),
      (id: string) => `/usage-metrics/deployed-products/${encodeURIComponent(id)}/metrics/search`,
      false,
    );
    fetchProdUsagesStats(
      productIds.map((id) => ({ id, payload })),
      (id: string) => `/usage-metrics/deployed-products/${encodeURIComponent(id)}/metrics/usage-counts/search`,
      false,
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeDepId, deployedProductsData, dateFrom, dateTo]);

  const handleTabChange = (_: SyntheticEvent, val: string) => setActiveEnv(val);

  const handleProductToggle = (deployedProductId: string) => {
    setExpandedProductIds((prev) => {
      const next = new Set(prev);
      if (next.has(deployedProductId)) {
        next.delete(deployedProductId);
        return next;
      }
      next.add(deployedProductId);
      if (!prodInstances.has(deployedProductId)) {
        fetchProdInstances(
          [
            {
              id: deployedProductId,
              payload: {
                filters: { deployedProductIds: [deployedProductId], startDate: dateFrom, endDate: dateTo },
                pagination: { offset: 0, limit: 50 },
              },
            },
          ],
          "/usage-metrics/instances/search",
          true,
        );
      }
      return next;
    });
  };

  const envTabs = useMemo(() => deployments.map((d) => ({ value: d.id, label: d.name })), [deployments]);

  const activeDeployment = deployments.find((d) => d.id === activeEnv);

  const productBreakdown = useMemo((): Omit<ProductBreakdownRowProps, "expanded" | "onToggle">[] => {
    if (!activeEnv) return [];
    const deployedProducts = (deployedProductsData?.deployedProducts ?? []).filter((p) => p.deployment?.id === activeEnv);
    if (deployedProducts.length === 0) return [];

    return deployedProducts.map((dp) => {
      const dpId = dp.id;
      const productName = dp.product?.name ?? "";
      const displayName = [productName, dp.version?.name].filter(Boolean).join(" ") || "Unknown";
      const version = dp.version?.name ?? extractVersion(undefined, productName);

      const metricsResp = prodMetricsStats.get(dpId);
      const sortedChart = [...(metricsResp?.chartData ?? [])].sort((a, b) => a.date.localeCompare(b.date));

      const instanceStats: StatSummary = computeStats(sortedChart.map((p) => p.instanceCount));

      const coreStats: StatSummary = metricsResp?.summary
        ? {
            curr: sortedChart.length > 0 ? sortedChart[sortedChart.length - 1].totalCores ?? 0 : 0,
            avg: Math.round(metricsResp.summary.avgCores ?? 0),
            min: metricsResp.summary.minCores ?? 0,
            max: metricsResp.summary.maxCores ?? 0,
          }
        : { curr: 0, avg: 0, min: 0, max: 0 };

      const usagesResp = prodUsagesStats.get(dpId);
      const countTypes = usagesResp?.summary.countTypes ?? {};
      const availableKeys = Object.keys(countTypes);
      const metricKeys = [
        ...KNOWN_METRIC_KEY_ORDER.filter((k) => availableKeys.includes(k)),
        ...availableKeys.filter((k) => !KNOWN_METRIC_KEY_ORDER.includes(k)),
      ];
      const summaryStats = metricKeys.map((key) => {
        const stat = countTypes[key];
        let value = 0;
        if (stat) {
          // The backend labels its aggregation in upper case ("SUM") and its
          // min/max/avg are per instance per day, so a total is not one of them.
          // Same as the customer portal: min and avg are shown as named, anything
          // else ("sum", unknown) falls back to max.
          switch (stat.aggregation?.toLowerCase()) {
            case "min":
              value = stat.min;
              break;
            case "avg":
              value = stat.avg;
              break;
            default:
              value = stat.max ?? 0;
          }
        }
        return {
          label: METRIC_CHART_CONFIG[key]?.title ?? key,
          value: fmtNumber(value),
        };
      });

      return {
        id: dpId,
        name: displayName,
        version,
        summaryStats,
        metricKeys,
        instanceStats,
        coreStats,
      };
    });
  }, [activeEnv, deployedProductsData, prodMetricsStats, prodUsagesStats]);

  const mainLoading = deploymentsLoading;

  const prodBreakdownLoading = (() => {
    if (!activeDepId) return deploymentsLoading;
    return deployedProductsLoading || !deployedProductsData;
  })();

  if (!canViewUsageMetrics) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center", py: 12 }}>
        <LockIcon size={52} color="var(--mui-palette-text-disabled, currentColor)" style={{ marginBottom: 16, opacity: 0.6 }} />
        <Typography variant="h6" fontWeight={600} gutterBottom>
          Access Restricted
        </Typography>
        <Typography variant="body2" color="text.secondary">
          Usage & Metrics data is restricted to authorized personnel only. This page is accessible to members of the
          Customer Success, Sales, and Sales Engineering teams.
        </Typography>
      </Box>
    );
  }

  return (
    <Box sx={{ p: 3 }}>
      <Typography variant="h5" sx={{ mb: 0.5 }}>
        Usage & Metrics
      </Typography>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
        Monitor transaction volumes and core usage across deployments
      </Typography>

      <Box sx={{ mb: 3 }}>
        <Typography variant="body2" fontWeight={600} sx={{ mb: 0.75, color: "text.secondary" }}>
          Project
        </Typography>
        <UsageProjectSelect
          value={selectedProjectId}
          label={selectedProjectLabel}
          onChange={(id, label) => {
            setSelectedProjectId(id);
            setSelectedProjectLabel(label);
          }}
        />
      </Box>

      {!selectedProjectId ? (
        <Box sx={{ textAlign: "center", py: 10 }}>
          <Typography color="text.secondary">Select a project to view usage and metrics.</Typography>
        </Box>
      ) : (
        <>
          <Paper variant="outlined" sx={{ mb: 3, borderRadius: 0, overflow: "hidden" }}>
            <Tabs
              value={activeEnv}
              onChange={handleTabChange}
              variant="scrollable"
              scrollButtons="auto"
              sx={{
                borderBottom: 1,
                borderColor: "divider",
                "& .MuiTab-root": { textTransform: "none", fontWeight: 500, minWidth: 100 },
              }}
            >
              {envTabs.map((tab) => (
                <Tab key={tab.value} label={tab.label} value={tab.value} />
              ))}
            </Tabs>
          </Paper>

          {mainLoading ? (
            <LinearProgress />
          ) : envTabs.length === 0 ? (
            <Typography color="text.secondary" sx={{ mb: 4 }}>
              No deployment data available.
            </Typography>
          ) : (
            <>
              <Typography variant="h6" fontWeight={700} sx={{ mb: 2 }}>
                {activeDeployment?.name}
                {activeDeployment?.type?.label && (
                  <Typography component="span" variant="body2" color="text.secondary" sx={{ ml: 1 }}>
                    · {activeDeployment.type.label}
                  </Typography>
                )}
              </Typography>
              <Box sx={{ display: "flex", alignItems: "center", gap: 1, mb: 2, flexWrap: "wrap" }}>
                <CalendarIcon size={18} />
                <Typography variant="body2" color="text.secondary" sx={{ mr: 1 }}>
                  Time Range:
                </Typography>

                {(["1M", "3M", "6M", "12M"] as TimeRange[]).map((r) => (
                  <Button
                    key={r}
                    size="small"
                    onClick={() => setTimeRange(r)}
                    variant={timeRange === r ? "contained" : "outlined"}
                    sx={{ borderRadius: "20px", textTransform: "none", minWidth: 52, fontWeight: timeRange === r ? 600 : 400 }}
                  >
                    {r}
                  </Button>
                ))}

                <Button
                  size="small"
                  onClick={() => {
                    if (timeRange !== "Custom") {
                      setPendingFrom(dateFrom);
                      setPendingTo(dateTo);
                      setTimeRange("Custom");
                    }
                  }}
                  variant={timeRange === "Custom" ? "contained" : "outlined"}
                  sx={{ borderRadius: "20px", textTransform: "none", minWidth: 64 }}
                >
                  Custom
                </Button>

                {timeRange === "Custom" && (
                  <>
                    <TextField
                      type="date"
                      size="small"
                      value={pendingFrom}
                      onChange={(e) => setPendingFrom(e.target.value)}
                      slotProps={{ inputLabel: { shrink: true }, htmlInput: { min: MIN_ALLOWED_DATE, max: todayStr() } }}
                      sx={{ width: 150, "& .MuiOutlinedInput-root": { borderRadius: "8px" } }}
                    />
                    <Typography variant="body2" color="text.secondary">
                      to
                    </Typography>
                    <TextField
                      type="date"
                      size="small"
                      value={pendingTo}
                      onChange={(e) => setPendingTo(e.target.value)}
                      slotProps={{ inputLabel: { shrink: true }, htmlInput: { min: MIN_ALLOWED_DATE, max: todayStr() } }}
                      sx={{ width: 150, "& .MuiOutlinedInput-root": { borderRadius: "8px" } }}
                    />
                    <Button
                      size="small"
                      variant="contained"
                      onClick={() => {
                        setCustomFrom(pendingFrom);
                        setCustomTo(pendingTo);
                      }}
                      disabled={
                        !pendingFrom ||
                        !pendingTo ||
                        isNaN(new Date(pendingFrom).getTime()) ||
                        isNaN(new Date(pendingTo).getTime()) ||
                        new Date(pendingFrom) >= new Date(pendingTo) ||
                        new Date(pendingTo).getTime() - new Date(pendingFrom).getTime() > MAX_RANGE_DAYS * 86_400_000
                      }
                      sx={{ borderRadius: "8px", textTransform: "none", px: 2 }}
                    >
                      Apply
                    </Button>
                    <Button
                      size="small"
                      variant="outlined"
                      onClick={() => setTimeRange("1M")}
                      sx={{ borderRadius: "8px", textTransform: "none" }}
                    >
                      Cancel
                    </Button>
                    <Box sx={{ ml: "auto" }}>
                      <Typography variant="caption" color="text.secondary">
                        Custom Range: {customFrom} → {customTo}
                      </Typography>
                    </Box>
                    {new Date(pendingFrom) >= new Date(pendingTo) && (
                      <Alert severity="error" sx={{ mt: 1, width: "100%", borderRadius: "8px" }}>
                        Start date must be before end date.
                      </Alert>
                    )}
                    {new Date(pendingFrom) < new Date(pendingTo) &&
                      new Date(pendingTo).getTime() - new Date(pendingFrom).getTime() > MAX_RANGE_DAYS * 86_400_000 && (
                        <Alert severity="warning" sx={{ mt: 1, width: "100%", borderRadius: "8px" }}>
                          This dashboard supports a maximum date range of {MAX_RANGE_DAYS} days. Please adjust your
                          selection.
                        </Alert>
                      )}
                  </>
                )}
              </Box>

              <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                Product breakdown for this deployment
              </Typography>

              {prodBreakdownLoading ? (
                <LinearProgress />
              ) : productBreakdown.length === 0 ? (
                <Typography color="text.secondary">No product data available for this deployment.</Typography>
              ) : (
                productBreakdown.map((p) => (
                  <ProductBreakdownRow
                    key={p.id}
                    {...p}
                    deploymentId={activeDepId}
                    coreMetrics={prodMetricsStats.get(p.id)}
                    usageCounts={prodUsagesStats.get(p.id)}
                    statsLoading={prodMetricsStatsLoading || prodUsagesStatsLoading}
                    instancesData={prodInstances.get(p.id)}
                    instancesLoading={prodInstancesLoading}
                    expanded={expandedProductIds.has(p.id)}
                    onToggle={() => handleProductToggle(p.id)}
                  />
                ))
              )}
            </>
          )}
        </>
      )}
    </Box>
  );
}
