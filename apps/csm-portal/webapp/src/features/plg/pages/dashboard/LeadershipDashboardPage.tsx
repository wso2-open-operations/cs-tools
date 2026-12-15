import { Box } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { useSearchParams } from "react-router";

import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { useDashboard } from "@features/plg/api/hooks";
import { DashboardCharts } from "@features/plg/components/DashboardCharts";
import { ErrorBlock, PageHeader } from "@features/plg/components/common";
import { PeriodSelect } from "@features/plg/components/PeriodSelect";
import { isoDaysAgo } from "@features/plg/components/period";
import { validDays } from "@features/plg/utils/drilldownRoute";

/** The PLG overview: the portfolio's charts (DashboardCharts), no tiles or queue counts. */
export default function LeadershipDashboardPage(): JSX.Element {
  // Opens on the period a drill-down's Back left it on (`?days=`), else the default.
  const [params] = useSearchParams();
  const [days, setDays] = useState(() => validDays(params.get("days")));
  const from = isoDaysAgo(days);
  const { data, error, isPlaceholderData } = useDashboard(from);
  // The charts are counts for every internal role; the rows behind them are the
  // worklist's, so only someone who may use PLG can open them.
  const { canUsePlg } = usePortalAccess();

  if (error) return <ErrorBlock error={error} />;

  return (
    // One root element, because csm-portal's AppLayout renders <Outlet /> into
    // a column flex box: a fragment would make each child its own flex item,
    // and an overflow:hidden card then clips instead of the page scrolling.
    <Box sx={{ display: "flex", flexDirection: "column" }}>
      <PageHeader
        title="PLG Overview"
        subtitle="Registrations, where they come from and which of them qualify"
        // Scopes the cohort charts only.
        actions={<PeriodSelect value={days} onChange={setDays} />}
      />

      {/* While the previous period's counts are still on screen (placeholder data), a click would
          open the new period's rows against the old period's numbers, so it is off until they arrive. */}
      <DashboardCharts data={data} drilldown={canUsePlg && !isPlaceholderData ? { days, from } : undefined} />
    </Box>
  );
}
