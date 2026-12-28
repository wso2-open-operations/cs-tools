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

import { Alert, Box, Button } from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import type { JSX } from "react";
import { Navigate, useNavigate, useSearchParams } from "react-router";

import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { PageHeader } from "@features/plg/components/common";
import { DrilldownTable } from "@features/plg/components/DrilldownTable";
import { RANGE_OPTIONS } from "@features/plg/components/period";
import { parseDrilldown } from "@features/plg/utils/drilldownRoute";

/** The address without its page, so turning a page does not remount the table. */
function segmentKey(p: URLSearchParams): string {
  const q = new URLSearchParams(p);
  q.delete("page");
  return q.toString();
}

/**
 * The registrations behind one clicked Overview chart segment.
 *
 * Everything it needs is in the address, so a reload or a shared link opens the
 * same list. Back returns to the Overview on the period it was left on.
 * The rows are the worklist's (the Overview itself is counts only), so a role
 * that may only read the Overview is sent back to it.
 */
export default function RegistrationDrilldownPage(): JSX.Element {
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const { canUsePlg } = usePortalAccess();
  const drilldown = parseDrilldown(params);

  if (!canUsePlg) return <Navigate to="/plg/overview" replace />;

  const back = (days?: number) => navigate(days ? `/plg/overview?days=${days}` : "/plg/overview");
  const period = drilldown ? RANGE_OPTIONS.find((o) => o.days === drilldown.days)?.label : undefined;

  return (
    <Box sx={{ display: "flex", flexDirection: "column" }}>
      <Button
        variant="text"
        size="small"
        startIcon={<ArrowLeft size={16} />}
        sx={{ alignSelf: "flex-start", mb: 1 }}
        onClick={() => back(drilldown?.days)}
      >
        Back
      </Button>
      {drilldown ? (
        <>
          <PageHeader title={drilldown.title} subtitle={period ? `Registrations counted in the chart · ${period}` : undefined} />
          {/* A new segment starts again on its first page; a page turn keeps the table. */}
          <DrilldownTable key={segmentKey(params)} query={drilldown.query} from={drilldown.from} />
        </>
      ) : (
        <Alert severity="warning">This link does not name a chart segment. Go back and click one.</Alert>
      )}
    </Box>
  );
}
