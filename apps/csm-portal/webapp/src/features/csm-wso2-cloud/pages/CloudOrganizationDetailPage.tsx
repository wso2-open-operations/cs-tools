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
  Button,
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
import { CircleArrowUp } from "@wso2/oxygen-ui-icons-react";
import { useEffect, useRef, useState, type JSX } from "react";
import { Link as RouterLink, useLocation, useParams } from "react-router";
import { useNavTransition } from "@hooks/useNavTransition";
import { useCheckUpgradeKind } from "@features/csm-wso2-cloud/api/useGetCloudSalesforce";
import { useGetCloudOrganization } from "@features/csm-wso2-cloud/api/useGetCloudOrganization";
import { useGetCloudOrganizationMau } from "@features/csm-wso2-cloud/api/useGetCloudOrganizationMau";
import { useGetCloudSubscriptions } from "@features/csm-wso2-cloud/api/useGetCloudSubscriptions";
import { useGetCloudRequests } from "@features/csm-wso2-cloud/api/useGetCloudRequests";
import ConfirmRequestDialog from "@features/csm-wso2-cloud/components/ConfirmRequestDialog";
import {
  BackButton,
  DangerZone,
  MetaCell,
  MetaGrid,
  NOT_CARRIED_OUT_PENDING,
  SectionCard,
} from "@features/csm-wso2-cloud/components/Wso2CloudCommon";
import { WSO2_CLOUD_BASE } from "@features/csm-wso2-cloud/config/wso2CloudNavItems";
import { backTarget } from "@features/csm-wso2-cloud/utils/searchState";
import {
  CLOUD_REGIONS,
  CLOUD_REQUEST_TYPE_LABELS,
  type CloudOrganization,
  type NewCloudRequest,
} from "@features/csm-wso2-cloud/types/wso2Cloud";
import { formatDateTime } from "@features/csm-wso2-cloud/utils/format";
import { mauFreshness, monthLabel, monthName, summarizeMau, utcMonthKey } from "@features/csm-wso2-cloud/utils/mau";

/** Shown where the Ops portal had a value that WSO2 Cloud's APIs do not give yet. */
const NOT_AVAILABLE_YET = "Not available from WSO2 Cloud yet";

/** The limits the Ops portal showed per organisation; no WSO2 Cloud API gives them yet. */
const LIMIT_LABELS = [
  "Service providers",
  "Identity providers",
  "Sub-organizations",
  "Support level",
];

function NotAvailable(): JSX.Element {
  return (
    <Typography component="span" variant="body2" color="text.secondary">
      {NOT_AVAILABLE_YET}
    </Typography>
  );
}

/**
 * The organisation's product plans, from its region's billing API (an audited call, made
 * once when the page opens).
 */
function SubscriptionPlans({ org }: { org: CloudOrganization }): JSX.Element {
  // The region whose Directory API knew the organisation is the billing API to ask.
  const region = CLOUD_REGIONS.find((r) => r === org.region.toLowerCase());
  const { data, isLoading, error } = useGetCloudSubscriptions(org.id, region);
  if (isLoading) return <Skeleton variant="rounded" width={240} height={18} />;
  if (error) {
    return (
      <Typography variant="body2" color="text.secondary">
        {error.message || "The plans could not be read from WSO2 Cloud."}
      </Typography>
    );
  }
  if (!data || data.length === 0) {
    return (
      <Typography variant="body2" color="text.secondary">
        No subscriptions.
      </Typography>
    );
  }
  return (
    <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
      {data.map((s) => (
        <li key={s.id}>
          <Typography variant="body2">
            {s.product}: <code>{s.planCode}</code> ({s.status})
          </Typography>
        </li>
      ))}
    </Box>
  );
}

const MAU_EXPLAINED =
  "Different people who used the WSO2 Cloud console for this organization in the month (UTC), counted once a day from Moesif.";

/** This month's MAU so far and last month's, for the Subscription card. */
function MauSummaryCell({ orgId, now }: { orgId: string; now: Date }): JSX.Element {
  const { data, isLoading, error } = useGetCloudOrganizationMau(orgId);
  if (isLoading) return <Skeleton variant="rounded" width={200} height={18} />;
  if (error) {
    return (
      <Typography variant="body2" color="text.secondary">
        {error.message || "Monthly active users could not be loaded."}
      </Typography>
    );
  }
  const months = data ?? [];
  if (months.length === 0) {
    return (
      <Typography variant="body2" color="text.secondary">
        No MAU recorded yet.
      </Typography>
    );
  }
  const { thisMonth, lastMonth } = summarizeMau(months, now);
  const parts: string[] = [];
  if (thisMonth) parts.push(`${thisMonth.activeUsers.toLocaleString("en-US")} this month so far`);
  if (lastMonth) parts.push(`${lastMonth.activeUsers.toLocaleString("en-US")} in ${monthName(lastMonth.month)}`);
  // Neither month counted (the job has not run lately): show the latest month there is.
  if (parts.length === 0) parts.push(`${months[0].activeUsers.toLocaleString("en-US")} in ${monthLabel(months[0].month)}`);
  const fresh = mauFreshness(months, now);
  return (
    <Box sx={{ display: "flex", flexDirection: "column" }}>
      <Typography variant="body2">{parts.join(", ")}</Typography>
      {/* Counted nightly: older than two days means the job has stopped, so say how old they are, in warning colour. */}
      {fresh &&
        (fresh.stale ? (
          <Typography variant="caption" color="warning.main" sx={{ fontWeight: 500 }}>
            Updated {fresh.daysAgo} days ago ({formatDateTime(fresh.updatedAt)})
          </Typography>
        ) : (
          <Typography variant="caption" color="text.secondary">
            Updated {formatDateTime(fresh.updatedAt)}
          </Typography>
        ))}
    </Box>
  );
}

/** The last 12 computed months of MAU, newest first. */
function MauHistory({ orgId, now }: { orgId: string; now: Date }): JSX.Element {
  const { data, isLoading, error } = useGetCloudOrganizationMau(orgId);
  const current = utcMonthKey(now);
  const months = data ?? [];
  return (
    <SectionCard title="Monthly active users">
      <Typography variant="body2" color="text.secondary">
        {MAU_EXPLAINED}
      </Typography>
      {error ? (
        <Alert severity="warning">{error.message || "Monthly active users could not be loaded."}</Alert>
      ) : (
        <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden", maxWidth: 480 }}>
          <TableContainer>
            <Table size="small" aria-label="Monthly active users by month" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
              <TableHead>
                <TableRow sx={{ bgcolor: "action.hover" }}>
                  <TableCell>Month</TableCell>
                  <TableCell align="right">Active users</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {isLoading ? (
                  <TableRow>
                    <TableCell colSpan={2}>
                      <Skeleton variant="rounded" height={24} />
                    </TableCell>
                  </TableRow>
                ) : months.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={2}>
                      <Typography variant="body2" color="text.secondary">
                        No MAU recorded yet.
                      </Typography>
                    </TableCell>
                  </TableRow>
                ) : (
                  months.map((m) => (
                    <TableRow key={m.month}>
                      <TableCell>
                        {monthLabel(m.month)}
                        {m.month === current ? " (so far)" : ""}
                      </TableCell>
                      <TableCell align="right">{m.activeUsers.toLocaleString("en-US")}</TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </TableContainer>
        </Box>
      )}
    </SectionCard>
  );
}

/**
 * One organisation, as WSO2 Cloud's Directory API describes it (id, handle, name and
 * region, read each time and never stored), its plans from billing, and the two actions an
 * account manager takes on it, Upgrade and Delete. Both raise a request for approval
 * rather than changing anything directly. Owner, creation date and limits, which the Ops
 * portal showed, are marked as not available until a WSO2 Cloud API gives them. Monthly
 * active users come from Moesif, counted once a day by csm-scheduled-tasks.
 *
 * Enterprise login (the organisation's IdP and domain mappings) is left out
 * on purpose: it does not work in the Ops portal either, and comes later.
 */
export default function CloudOrganizationDetailPage(): JSX.Element {
  const { organizationId } = useParams<{ organizationId: string }>();
  // Keyed on the organisation, so moving to another one (the route does not remount on a
  // param change) drops the open delete dialog, the "request raised" note and a running
  // Upgrade check; the check's own cleanup still stops it from opening anything.
  return <OrganizationDetail key={organizationId} />;
}

function OrganizationDetail(): JSX.Element {
  const { organizationId } = useParams<{ organizationId: string }>();
  const navigate = useNavTransition();
  const location = useLocation();
  const backTo = backTarget(location.state, `${WSO2_CLOUD_BASE}/organizations`);
  const here = `${location.pathname}${location.search}`;

  const { data: org, isLoading, isError, error } = useGetCloudOrganization(organizationId);
  const { data: requests } = useGetCloudRequests();
  // Kept in state: the React Compiler would cache a clock read in render (see the webapp's CLAUDE.md).
  const [now] = useState(() => new Date());
  const [deleteRequest, setDeleteRequest] = useState<NewCloudRequest | null>(null);
  const [raised, setRaised] = useState(false);
  const checkUpgradeKind = useCheckUpgradeKind();
  // The organisation whose Upgrade check is running. Each check takes a number; leaving the
  // page or moving to another organisation bumps it, so a check that ends after that opens nothing.
  const [checkingOrgId, setCheckingOrgId] = useState<string>();
  const upgradeCheck = useRef(0);
  useEffect(
    () => () => {
      upgradeCheck.current += 1;
    },
    [organizationId],
  );

  const back = <BackButton onClick={() => navigate(backTo.path, { state: backTo.state })} />;

  if (isLoading) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Skeleton variant="rounded" width={280} height={32} />
        <Skeleton variant="rounded" height={160} />
      </Box>
    );
  }

  if (isError) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Typography variant="h5">Organization could not be loaded</Typography>
        <Typography variant="body2" color="text.secondary">
          {error?.message || "WSO2 Cloud did not answer."}
        </Typography>
      </Box>
    );
  }

  if (!org) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Typography variant="h5">Organization not found</Typography>
        <Typography variant="body2" color="text.secondary">
          No organization with id <code>{organizationId}</code>.
        </Typography>
      </Box>
    );
  }

  const pending = (requests?.requests ?? []).filter(
    (r) => r.status === "pending" && r.target.kind === "organization" && r.target.id === org.id,
  );

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
      {back}

      <Box>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
          <Typography variant="h5">{org.handle || org.id}</Typography>
        </Box>
        <Typography variant="body2" color="text.secondary" sx={{ fontFamily: "monospace" }}>
          {org.id}
        </Typography>
      </Box>

      {raised && (
        <Alert severity="success" onClose={() => setRaised(false)}>
          Request raised. Follow it under{" "}
          <Link component={RouterLink} to={`${WSO2_CLOUD_BASE}/requests?tab=mine`}>
            My requests
          </Link>
          .
        </Alert>
      )}
      {pending.length > 0 && (
        <Alert severity="info">
          Waiting for approval:{" "}
          {pending.map((r) => `${CLOUD_REQUEST_TYPE_LABELS[r.type]} (${r.summary})`).join(", ")}.
        </Alert>
      )}

      <SectionCard title="Organization information">
        <MetaGrid>
          <MetaCell label="Organization ID" mono>
            {org.id}
          </MetaCell>
          <MetaCell label="Handle">{org.handle}</MetaCell>
          <MetaCell label="Name">{org.name}</MetaCell>
          <MetaCell label="Region">{org.region.toUpperCase()}</MetaCell>
          <MetaCell label="Owner">
            <NotAvailable />
          </MetaCell>
          <MetaCell label="Created">
            <NotAvailable />
          </MetaCell>
        </MetaGrid>
      </SectionCard>

      <SectionCard
        title="Subscription"
        action={
          <Button
            variant="contained"
            size="small"
            startIcon={<CircleArrowUp size={16} />}
            disabled={checkingOrgId === org.id}
            onClick={async () => {
              // The subscription is checked here: an org under a Salesforce account with an active subscription is
              // a customer upgrade, anything else an internal one.
              const check = ++upgradeCheck.current;
              setCheckingOrgId(org.id);
              const upgradeKind = await checkUpgradeKind(org.id);
              if (check !== upgradeCheck.current) return;
              navigate(`${WSO2_CLOUD_BASE}/organizations/${org.id}/upgrade`, {
                // fromState: Back from the upgrade form returns here with this page's own way back.
                state: { from: here, fromState: location.state, upgradeKind },
              });
            }}
          >
            {checkingOrgId === org.id ? "Checking…" : "Upgrade"}
          </Button>
        }
      >
        <MetaGrid>
          <MetaCell label="Plans">
            <SubscriptionPlans org={org} />
          </MetaCell>
          <MetaCell label="Monthly active users">
            <MauSummaryCell orgId={org.id} now={now} />
          </MetaCell>
          {LIMIT_LABELS.map((label) => (
            <MetaCell key={label} label={label}>
              <NotAvailable />
            </MetaCell>
          ))}
        </MetaGrid>
      </SectionCard>

      <MauHistory orgId={org.id} now={now} />

      <DangerZone
        actions={[
          {
            title: "Delete organization",
            description: "Raises a request to permanently delete this organization.",
            buttonLabel: "Delete",
            onClick: () =>
              setDeleteRequest({
                type: "delete_organization",
                target: { kind: "organization", id: org.id, label: org.handle },
              }),
          },
        ]}
      />

      <ConfirmRequestDialog
        request={deleteRequest}
        title={`Delete ${org.handle}?`}
        body={`This saves a request to delete the organization and everything in it. ${NOT_CARRIED_OUT_PENDING}`}
        confirmLabel="Request deletion"
        onClose={() => setDeleteRequest(null)}
        onRaised={() => {
          setDeleteRequest(null);
          setRaised(true);
        }}
      />
    </Box>
  );
}
