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

import { Alert, Box, Tab, Tabs, Typography } from "@wso2/oxygen-ui";
import { useMemo, useState, type JSX } from "react";
import { useSearchParams } from "react-router";
import AuditRequestsPanel from "@features/csm-admin/audit-log/AuditRequestsPanel";
import AuditedTablesPanel from "@features/csm-admin/audit-log/AuditedTablesPanel";
import AuditLogViewer from "@features/csm-admin/audit-log/AuditLogViewer";
import { useCurrentUser } from "@context/current-user/CurrentUserContext";
import { useGetAuditChangeRequests, useGetAuditTables } from "@features/csm-admin/audit-log/useAuditLog";

type AuditLogView = "log" | "tables" | "requests";

/**
 * Settings > Audit log (admin only; CsmAuditLogRouteGuard, the tab filter in
 * CsmAdminLayout, and the backend's PermAdmin all enforce it). Two parts: the log
 * itself, filtered and paged, and which tables are audited. Turning a table on or off,
 * or changing what is logged, is a request that another admin approves in the Requests
 * tab, never a direct change. The log holds old and new values of every audited field, so
 * this is for admins only.
 */
export default function CsmAuditLogPage(): JSX.Element {
  // A link to a request ("?view=requests&request=<id>") opens the Requests tab on it. Everything
  // else about the page is local, so a link without these parameters opens on the log as before.
  const [params] = useSearchParams();
  const linkedView = params.get("view");
  const linkedRequest = params.get("request") ?? undefined;
  const [view, setView] = useState<AuditLogView>(linkedView === "requests" || linkedView === "tables" ? linkedView : "log");
  // A link opened while this page is showing changes the address without remounting it.
  const linkKey = `${linkedView ?? ""}|${linkedRequest ?? ""}`;
  const [seenLink, setSeenLink] = useState(linkKey);
  if (linkKey !== seenLink) {
    setSeenLink(linkKey);
    setView(linkedView === "requests" || linkedView === "tables" ? linkedView : "log");
  }
  const tables = useGetAuditTables();
  const { user } = useCurrentUser();
  const pending = useGetAuditChangeRequests("PENDING");
  const pendingRequests = pending.data?.requests ?? [];
  const tableNames = useMemo(() => (tables.data ?? []).filter((t) => t.status !== "UNREGISTERED").map((t) => t.tableName), [tables.data]);

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Box>
        <Typography variant="h6">Audit log</Typography>
        <Typography variant="body2" color="text.secondary">
          See who changed what, and when. Updates and deletes on audited tables are recorded with the old and new values
          and kept for about 18 months.
        </Typography>
      </Box>
      {tables.isError && (
        <Alert severity="warning">
          The audit log is not available. It may not be switched on in this environment yet.
        </Alert>
      )}
      <Tabs value={view} onChange={(_, next: AuditLogView) => setView(next)} aria-label="Audit log views">
        <Tab value="log" label="Log" id="audit-tab-log" aria-controls={view === "log" ? "audit-panel" : undefined} />
        <Tab value="tables" label="Audit settings" id="audit-tab-tables" aria-controls={view === "tables" ? "audit-panel" : undefined} />
        <Tab
          value="requests"
          label={pendingRequests.length > 0 ? `Requests (${pendingRequests.length})` : "Requests"}
          id="audit-tab-requests"
          aria-controls={view === "requests" ? "audit-panel" : undefined}
        />
      </Tabs>
      {view === "tables" && pending.isError && (
        <Alert severity="warning">
          Could not check which requests are waiting for approval, so a table may already have one. A second request for it is refused.
        </Alert>
      )}
      <Box role="tabpanel" id="audit-panel" aria-labelledby={`audit-tab-${view}`}>
        {view === "log" ? (
          <AuditLogViewer tableNames={tableNames} />
        ) : view === "tables" ? (
          <AuditedTablesPanel
            tables={tables.data ?? []}
            pendingRequests={pendingRequests}
            isLoading={tables.isLoading}
            isError={tables.isError}
          />
        ) : (
          <AuditRequestsPanel currentEmail={user?.email} focusRequestId={linkedRequest} />
        )}
      </Box>
    </Box>
  );
}
