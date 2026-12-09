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
  Card,
  Chip,
  Link,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import { Server } from "@wso2/oxygen-ui-icons-react";
import type { JSX, MouseEvent } from "react";
import { Link as RouterLink, useLocation } from "react-router";
import { useNavTransition } from "@hooks/useNavTransition";
import RefreshButton from "@components/RefreshButton";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import type { BeDeploymentAlertsStatus } from "@api/backend/types";
import { useGetIncidentDeploymentAlerts } from "@features/csm-operations/api/useSreAlerts";
import {
  sreAlertIncidentState,
  sreAlertSeverityColor,
  sreAlertSeverityLabel,
} from "@features/csm-operations/utils/sreAlerts";
import { incidentStateColor, incidentStateLabel } from "@features/csm-operations/utils/incidents";

const COLUMNS = ["Number", "Gateway received", "Severity", "Metric", "Incident"];
const SKELETON_ROWS = 3;

/** Why the panel lists nothing, for every status but `listed`. */
const STATUS_MESSAGES: Record<Exclude<BeDeploymentAlertsStatus, "listed">, string> = {
  no_alerts: "No alerts are linked to this incident, so there is no deployment to compare.",
  no_deployment: "This incident's first alert names no service or environment, so there is no deployment to compare.",
  default_service:
    "This incident is on the default service: CSM did not know its alert's service, so alerts are not grouped by it.",
};

/**
 * Shown for an empty answer and for a status this build does not know (the API is not bound by the type), so the
 * card always says something instead of rendering empty.
 */
const FALLBACK_MESSAGE = "No deployment alerts to show for this incident.";

/** The message for a status other than `listed`, or the fallback for one this build does not know. */
function statusMessage(status: string): string {
  return (STATUS_MESSAGES as Record<string, string | undefined>)[status] ?? FALLBACK_MESSAGE;
}

const TIME_ONLY: Intl.DateTimeFormatOptions = { timeStyle: "short" };

interface IncidentDeploymentAlertsPanelProps {
  /** UUID of the incident whose deployment is shown. */
  incidentId: string;
}

/**
 * The incident's deployment panel (`GET /incidents/{id}/deployment-alerts`), on its Alerts tab under the
 * incident's own alerts: other alerts from the service and environment of the incident's first alert, received
 * around it, oldest first, each with the incident it went to. Read only: it groups nothing. A row opens the alert
 * with Back returning to this tab.
 */
export default function IncidentDeploymentAlertsPanel({ incidentId }: IncidentDeploymentAlertsPanelProps): JSX.Element {
  const navigate = useNavTransition();
  const location = useLocation();
  const { data, isLoading, isError, isFetching, refetch, dataUpdatedAt } = useGetIncidentDeploymentAlerts(incidentId);
  const listed = data?.status === "listed";
  const alerts = listed ? data.alerts : [];
  const total = listed ? data.total : 0;
  const navState = { from: `${location.pathname}${location.search}`, parentState: location.state ?? null };
  const windowStart = formatBackendTimestampForDisplay(data?.windowStart, TIME_ONLY);
  const windowEnd = formatBackendTimestampForDisplay(data?.windowEnd, TIME_ONLY);

  let body: JSX.Element | null = null;
  if (isError) {
    body = (
      <Typography variant="body2" color="error">
        Could not load the alerts of this incident's deployment.
      </Typography>
    );
  } else if (!isLoading && (!data || data.status !== "listed")) {
    body = (
      <Typography variant="body2" color="text.secondary">
        {data ? statusMessage(data.status) : FALLBACK_MESSAGE}
      </Typography>
    );
  }

  return (
    <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }} data-testid="deployment-alerts-panel">
      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 1 }}>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 0.25, minWidth: 0 }}>
          <Box sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
            <Server size={16} />
            <Typography variant="subtitle2">
              Same deployment{listed && total > 0 ? ` (${total})` : ""}
            </Typography>
          </Box>
          {listed && (
            <Typography variant="caption" color="text.secondary" noWrap>
              {data.service} · {data.environment}
              {windowStart && windowEnd ? `, received ${windowStart} – ${windowEnd}` : ""}
            </Typography>
          )}
        </Box>
        <RefreshButton
          onRefresh={() => void refetch()}
          isFetching={isFetching}
          updatedAt={dataUpdatedAt}
          label="Refresh deployment alerts"
        />
      </Box>

      {body ?? (
        <>
          <TableContainer>
            <Table size="small" sx={{ width: "100%" }}>
              <TableHead>
                <TableRow>
                  {COLUMNS.map((col) => (
                    <TableCell key={col} sx={{ whiteSpace: "nowrap" }}>
                      {col}
                    </TableCell>
                  ))}
                </TableRow>
              </TableHead>
              <TableBody>
                {isLoading ? (
                  Array.from({ length: SKELETON_ROWS }, (_, i) => (
                    <TableRow key={i}>
                      {COLUMNS.map((col) => (
                        <TableCell key={col}>
                          <Skeleton variant="text" />
                        </TableCell>
                      ))}
                    </TableRow>
                  ))
                ) : alerts.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={COLUMNS.length} align="center">
                      <Typography variant="body2" color="text.secondary">
                        No other alerts from this deployment around this incident's first alert.
                      </Typography>
                    </TableCell>
                  </TableRow>
                ) : (
                  alerts.map((a) => {
                    const alertPath = `/operations/alerts/${encodeURIComponent(a.id)}`;
                    return (
                      <TableRow
                        key={a.id}
                        hover
                        onClick={() => navigate(alertPath, { state: navState })}
                        sx={{ cursor: "pointer" }}
                      >
                        <TableCell sx={{ whiteSpace: "nowrap" }}>
                          <Typography
                            component={RouterLink}
                            to={alertPath}
                            state={navState}
                            variant="body2"
                            onClick={(e: MouseEvent) => e.stopPropagation()}
                            sx={{ color: "inherit", textDecoration: "none", fontFamily: "monospace" }}
                          >
                            {a.number || a.id}
                          </Typography>
                        </TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>
                          {formatBackendTimestampForDisplay(a.receivedOn, { dateStyle: "medium", timeStyle: "short" }) ??
                            "—"}
                        </TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>
                          {a.severity ? (
                            <Chip
                              size="small"
                              variant="outlined"
                              color={sreAlertSeverityColor(a.severity)}
                              label={sreAlertSeverityLabel(a.severity)}
                            />
                          ) : (
                            "—"
                          )}
                        </TableCell>
                        <TableCell sx={{ maxWidth: 240 }}>
                          <Typography variant="body2" noWrap title={a.metricName || undefined}>
                            {a.metricName || "—"}
                          </Typography>
                        </TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>
                          {a.incident ? (
                            <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                              <Link
                                component={RouterLink}
                                to={`/operations/incidents/${encodeURIComponent(a.incident.id)}`}
                                state={navState}
                                // The row opens the alert; this link opens the incident instead.
                                onClick={(e: MouseEvent) => e.stopPropagation()}
                                sx={{ fontFamily: "monospace" }}
                                title={a.incident.subject || undefined}
                              >
                                {a.incident.number || a.incident.id}
                              </Link>
                              {a.incident.state && (
                                <Chip
                                  size="small"
                                  variant="outlined"
                                  color={incidentStateColor(sreAlertIncidentState(a.incident.state))}
                                  label={incidentStateLabel(sreAlertIncidentState(a.incident.state))}
                                  sx={{ height: 20, fontSize: 11 }}
                                />
                              )}
                            </Box>
                          ) : (
                            <Typography variant="body2" color="text.secondary">
                              Not linked
                            </Typography>
                          )}
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </TableContainer>
          {total > alerts.length && (
            <Typography variant="caption" color="text.secondary">
              Showing the first {alerts.length} of {total}.
            </Typography>
          )}
        </>
      )}
    </Card>
  );
}
