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
import AuditedTablesPanel from "@features/csm-admin/audit-log/AuditedTablesPanel";
import AuditLogViewer from "@features/csm-admin/audit-log/AuditLogViewer";
import { useGetAuditTables } from "@features/csm-admin/audit-log/useAuditLog";

type AuditLogView = "log" | "tables";

/**
 * Settings > Audit log (admin only; CsmAuditLogRouteGuard, the tab filter in
 * CsmAdminLayout, and the backend's PermAdmin all enforce it). Two parts: the log
 * itself, filtered and paged, and which tables are audited, where a table can be
 * turned on or off. The log holds old and new values of every audited field, so
 * this is for admins only.
 */
export default function CsmAuditLogPage(): JSX.Element {
  const [view, setView] = useState<AuditLogView>("log");
  const tables = useGetAuditTables();
  const tableNames = useMemo(() => (tables.data ?? []).filter((t) => t.status !== "UNREGISTERED").map((t) => t.tableName), [tables.data]);

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Box>
        <Typography variant="h6">Audit log</Typography>
        <Typography variant="body2" color="text.secondary">
          Who changed what. Every update and delete of an audited table is recorded with the old and new value, who made
          the change and when. Rows are kept for about 18 months.
        </Typography>
      </Box>
      {tables.isError && (
        <Alert severity="warning">
          The audit log is not available. It may not be switched on in this environment yet.
        </Alert>
      )}
      <Tabs value={view} onChange={(_, next: AuditLogView) => setView(next)} aria-label="Audit log views">
        <Tab value="log" label="Log" />
        <Tab value="tables" label="Audited tables" />
      </Tabs>
      {view === "log" ? (
        <AuditLogViewer tableNames={tableNames} />
      ) : (
        <AuditedTablesPanel tables={tables.data ?? []} isLoading={tables.isLoading} isError={tables.isError} />
      )}
    </Box>
  );
}
