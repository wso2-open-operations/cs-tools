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
  Alert,
  Box,
  Card,
  Chip,
  Link,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import { Sparkles } from "@wso2/oxygen-ui-icons-react";
import { Fragment, type JSX } from "react";
import { Link as RouterLink, useLocation } from "react-router";
import RefreshButton from "@components/RefreshButton";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import type { BeIncidentSmartIncident, BeSmartIncidentDetail } from "@api/backend/types";
import {
  sreAlertIncidentState,
  sreAlertSeverityColor,
  sreAlertSeverityLabel,
} from "@features/csm-operations/utils/sreAlerts";
import { incidentStateColor, incidentStateLabel } from "@features/csm-operations/utils/incidents";
import { smartConfidenceLabel } from "@features/csm-operations/utils/smartIncidents";

const MEMBER_COLUMNS = ["Alert", "Gateway received", "Severity", "Metric", "Incident"];
const TIME_ONLY: Intl.DateTimeFormatOptions = { timeStyle: "short" };

interface IncidentSmartIncidentPanelProps {
  /** `GET /incidents/{id}/smart-incident`, read by the page (it also needs it for the resolve warning). */
  data: BeIncidentSmartIncident | null | undefined;
  isFetching: boolean;
  dataUpdatedAt: number;
  onRefresh: () => void;
}

type NavState = { from: string; parentState: unknown };

function alertPath(id: string): string {
  return `/operations/alerts/${encodeURIComponent(id)}`;
}

function incidentPath(id: string): string {
  return `/operations/incidents/${encodeURIComponent(id)}`;
}

function StateChip({ state }: { state: string | undefined }): JSX.Element | null {
  if (!state) return null;
  const s = sreAlertIncidentState(state);
  return (
    <Chip
      size="small"
      variant="outlined"
      color={incidentStateColor(s)}
      label={incidentStateLabel(s)}
      sx={{ height: 20, fontSize: 11 }}
    />
  );
}

/**
 * The smart incident side of an incident, on its Alerts tab. For a smart incident: what the AI grouped into it and
 * why (summary, reasoning, the root causes ranked with their confidence and evidence alerts) and every grouped alert
 * with the incident it raised. For an incident whose alerts were grouped into a smart incident: a banner naming it.
 * Renders nothing otherwise.
 */
export default function IncidentSmartIncidentPanel({
  data,
  isFetching,
  dataUpdatedAt,
  onRefresh,
}: IncidentSmartIncidentPanelProps): JSX.Element | null {
  const location = useLocation();
  const navState: NavState = { from: `${location.pathname}${location.search}`, parentState: location.state ?? null };
  const partOf = data?.partOf ?? [];

  if (!data) return null;
  if (!data.smartIncident) {
    if (partOf.length === 0) return null;
    return (
      <Alert severity="info" icon={<Sparkles size={18} />} data-testid="smart-incident-part-of">
        This incident's alerts were grouped into smart incident{partOf.length > 1 ? "s" : ""}{" "}
        {partOf.map((ref, i) => (
          <Fragment key={ref.incidentId}>
            {i > 0 && ", "}
            <Link component={RouterLink} to={incidentPath(ref.incidentId)} state={navState} title={ref.subject || undefined}>
              {ref.number || ref.incidentId}
            </Link>{" "}
            ({incidentStateLabel(sreAlertIncidentState(ref.state))})
          </Fragment>
        ))}
        . Resolving {partOf.length > 1 ? "one of them" : "it"} resolves this incident too.
      </Alert>
    );
  }

  return (
    <SmartIncidentCard
      smart={data.smartIncident}
      navState={navState}
      isFetching={isFetching}
      dataUpdatedAt={dataUpdatedAt}
      onRefresh={onRefresh}
    />
  );
}

function SmartIncidentCard({
  smart,
  navState,
  isFetching,
  dataUpdatedAt,
  onRefresh,
}: {
  smart: BeSmartIncidentDetail;
  navState: NavState;
  isFetching: boolean;
  dataUpdatedAt: number;
  onRefresh: () => void;
}): JSX.Element {
  const windowStart = formatBackendTimestampForDisplay(smart.windowStart, TIME_ONLY);
  const windowEnd = formatBackendTimestampForDisplay(smart.windowEnd, TIME_ONLY);
  const rootCauses = [...(smart.rootCauses ?? [])].sort((a, b) => a.rank - b.rank);
  const members = smart.members ?? [];

  return (
    <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }} data-testid="smart-incident-panel">
      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 1 }}>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 0.25, minWidth: 0 }}>
          <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, flexWrap: "wrap" }}>
            <Sparkles size={16} />
            <Typography variant="subtitle2">Smart incident ({members.length} alerts)</Typography>
            {smart.aiGenerated && <Chip size="small" variant="outlined" color="info" label="AI generated" />}
          </Box>
          <Typography variant="caption" color="text.secondary" noWrap>
            {smart.service} · {smart.environment}
            {windowStart && windowEnd ? `, alerts received ${windowStart} – ${windowEnd}` : ""}
          </Typography>
        </Box>
        <RefreshButton
          onRefresh={onRefresh}
          isFetching={isFetching}
          updatedAt={dataUpdatedAt}
          label="Refresh smart incident"
        />
      </Box>

      {smart.aiGenerated && (
        <Alert severity="info">
          An AI analysis grouped these alerts and wrote the summary and root causes below from the alerts' fields. Check
          them before acting on them. Resolving this incident resolves every open incident its alerts raised.
        </Alert>
      )}
      {smart.leftover && (
        <Typography variant="body2" color="text.secondary">
          These alerts could not be placed under a single root cause.
        </Typography>
      )}

      {smart.summary && (
        <Box>
          <Typography variant="overline" color="text.secondary">
            Summary
          </Typography>
          <Typography variant="body2" sx={{ whiteSpace: "pre-wrap" }}>
            {smart.summary}
          </Typography>
        </Box>
      )}
      {smart.reasoning && (
        <Box>
          <Typography variant="overline" color="text.secondary">
            Reasoning
          </Typography>
          <Typography variant="body2" sx={{ whiteSpace: "pre-wrap" }}>
            {smart.reasoning}
          </Typography>
        </Box>
      )}

      {rootCauses.length > 0 && (
        <Box>
          <Typography variant="overline" color="text.secondary">
            Root causes, most likely first
          </Typography>
          <Box component="ol" sx={{ m: 0, pl: 2.5, display: "flex", flexDirection: "column", gap: 1 }}>
            {rootCauses.map((rc) => (
              <Box component="li" key={rc.rank} data-testid="smart-root-cause">
                <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
                  <Typography variant="body2">{rc.description}</Typography>
                  <Chip
                    size="small"
                    variant="outlined"
                    label={`Confidence ${smartConfidenceLabel(rc.confidenceScore)}`}
                    sx={{ height: 20, fontSize: 11 }}
                  />
                </Box>
                {(rc.evidence ?? []).length > 0 && (
                  <Typography variant="caption" color="text.secondary">
                    Evidence:{" "}
                    {rc.evidence.map((e, i) => (
                      <Fragment key={e.alertId}>
                        {i > 0 && ", "}
                        <Link component={RouterLink} to={alertPath(e.alertId)} state={navState} sx={{ fontFamily: "monospace" }}>
                          {e.alertNumber || e.alertId}
                        </Link>
                      </Fragment>
                    ))}
                  </Typography>
                )}
              </Box>
            ))}
          </Box>
        </Box>
      )}

      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer>
          <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
            <TableHead>
              <TableRow sx={{ bgcolor: "action.hover" }}>
                {MEMBER_COLUMNS.map((col) => (
                  <TableCell key={col} sx={{ whiteSpace: "nowrap" }}>
                    {col}
                  </TableCell>
                ))}
              </TableRow>
            </TableHead>
            <TableBody>
              {members.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={MEMBER_COLUMNS.length} align="center">
                    <Typography variant="body2" color="text.secondary">
                      No alerts are recorded for this smart incident.
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                members.map((m) => (
                  <TableRow key={m.alertId} data-testid="smart-member-row">
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      <Link component={RouterLink} to={alertPath(m.alertId)} state={navState} sx={{ fontFamily: "monospace" }}>
                        {m.alertNumber || m.alertId}
                      </Link>
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {formatBackendTimestampForDisplay(m.receivedOn, { dateStyle: "medium", timeStyle: "short" }) ?? "—"}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {m.severity ? (
                        <Chip
                          size="small"
                          variant="outlined"
                          color={sreAlertSeverityColor(m.severity)}
                          label={sreAlertSeverityLabel(m.severity)}
                        />
                      ) : (
                        "—"
                      )}
                    </TableCell>
                    <TableCell sx={{ maxWidth: 240 }}>
                      <Typography variant="body2" noWrap title={m.metricName || undefined}>
                        {m.metricName || "—"}
                      </Typography>
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {m.incidentId ? (
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Link component={RouterLink} to={incidentPath(m.incidentId)} state={navState} sx={{ fontFamily: "monospace" }}>
                            {m.incidentNumber || m.incidentId}
                          </Link>
                          <StateChip state={m.incidentState} />
                        </Box>
                      ) : (
                        <Typography variant="body2" color="text.secondary">
                          Not linked
                        </Typography>
                      )}
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </TableContainer>
      </Box>
    </Card>
  );
}
