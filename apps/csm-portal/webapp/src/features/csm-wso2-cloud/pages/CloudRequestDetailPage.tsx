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
import { useState, type JSX } from "react";
import { Link as RouterLink, useLocation, useParams } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { useNavTransition } from "@hooks/useNavTransition";
import { useIdTokenClaims } from "@hooks/useIdTokenClaims";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { useGetCloudRequest } from "@features/csm-wso2-cloud/api/useGetCloudRequest";
import { useGetCloudTargetName } from "@features/csm-wso2-cloud/api/useGetCloudTargetName";
import { useCloudDecisionPending } from "@features/csm-wso2-cloud/api/usePatchCloudRequest";
import ApproveRequestDialog from "@features/csm-wso2-cloud/components/ApproveRequestDialog";
import { useLinkCloudRequestSalesforce } from "@features/csm-wso2-cloud/api/useLinkCloudRequestSalesforce";
import CancelRequestDialog from "@features/csm-wso2-cloud/components/CancelRequestDialog";
import RejectRequestDialog from "@features/csm-wso2-cloud/components/RejectRequestDialog";
import {
  BackButton,
  MetaCell,
  MetaGrid,
  NOT_CARRIED_OUT_APPROVED,
  NOT_CARRIED_OUT_PENDING,
  RequestStatusChip,
  SectionCard,
} from "@features/csm-wso2-cloud/components/Wso2CloudCommon";
import { formatDate, formatDateTime } from "@features/csm-wso2-cloud/utils/format";
import { backTarget } from "@features/csm-wso2-cloud/utils/searchState";
import { WSO2_CLOUD_BASE } from "@features/csm-wso2-cloud/config/wso2CloudNavItems";
import {
  CLOUD_REGION_LABELS,
  CLOUD_REQUEST_TYPE_LABELS,
  type CloudRegion,
  type CloudRequest,
  type CloudRequestType,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

/** What approving each kind of request does, for the ones with nothing to compare. */
const REQUEST_EFFECTS: Record<Exclude<CloudRequestType, "upgrade_organization" | "raise_ai_credit_limit">, string> = {
  delete_organization: "The organization and everything in it is permanently deleted.",
  lock_user: "The user can no longer sign in until unlocked.",
  unlock_user: "The user can sign in again, and failed sign-in attempts are reset.",
  disable_user: "The user can no longer access the system until enabled.",
  enable_user: "The user can access the system again.",
  delete_user: "The user account is permanently deleted.",
};

/**
 * One request in full: what it changes, who raised it and, once decided, who
 * decided it and why. Pending requests can be approved or rejected here, and
 * cancelled by the person who raised them.
 */
export default function CloudRequestDetailPage(): JSX.Element {
  const { requestId } = useParams<{ requestId: string }>();
  const navigate = useNavTransition();
  const location = useLocation();
  const backTo = backTarget(location.state, `${WSO2_CLOUD_BASE}/requests`);
  const here = `${location.pathname}${location.search}`;
  const me = useIdTokenClaims()?.email ?? "you";
  const { isAdmin } = usePortalAccess();

  const { data: request, isLoading, isError, error, refetch } = useGetCloudRequest(requestId);
  const deciding = useCloudDecisionPending();
  const [rejecting, setRejecting] = useState<CloudRequest | null>(null);
  const [approving, setApproving] = useState<CloudRequest | null>(null);
  const [cancelling, setCancelling] = useState<CloudRequest | null>(null);
  // The org's handle or the user's email is not stored with the request: read it live.
  const targetName = useGetCloudTargetName(
    request?.target,
    request?.upgrade?.region ?? request?.creditLimit?.region,
  );

  const back = <BackButton onClick={() => navigate(backTo.path, { state: backTo.state })} />;

  if (isLoading) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Skeleton variant="rounded" width={280} height={32} />
        <Skeleton variant="rounded" height={200} />
      </Box>
    );
  }

  // A failed read is not a missing request: say it failed and offer a retry.
  if (isError) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <QueryErrorState
          message={error?.message || "Failed to load the request."}
          error={error}
          onRetry={() => void refetch()}
        />
      </Box>
    );
  }

  if (!request) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Typography variant="h5">Request not found</Typography>
        <Typography variant="body2" color="text.secondary">
          No request with id <code>{requestId}</code>. It may have been cancelled.
        </Typography>
      </Box>
    );
  }

  const pending = request.status === "pending";
  // An approver's own customer upgrade is applied when it is raised, so nobody else approved it.
  const appliedByRequester =
    request.upgrade?.kind === "customer" && request.resolvedBy?.toLowerCase() === request.requestedBy.toLowerCase();
  const targetPath =
    request.target.kind === "organization"
      ? `${WSO2_CLOUD_BASE}/organizations/${request.target.id}`
      : `${WSO2_CLOUD_BASE}/users/${request.target.id}`;

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
      {back}

      <Box
        sx={{
          display: "flex",
          alignItems: "flex-start",
          justifyContent: "space-between",
          gap: 2,
          flexWrap: "wrap",
        }}
      >
        <Box>
          <Box sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
            <Typography variant="h5">{request.number}</Typography>
            <RequestStatusChip status={request.status} />
          </Box>
          <Typography variant="body2" color="text.secondary">
            {CLOUD_REQUEST_TYPE_LABELS[request.type]}: {request.summary}
          </Typography>
        </Box>
        {pending && (
          <Box sx={{ display: "flex", gap: 1 }}>
            {/* The requester or an admin; the backend enforces the same rule. */}
            {(request.requestedBy.toLowerCase() === me.toLowerCase() || isAdmin) && (
              <Button color="error" onClick={() => setCancelling(request)}>
                Cancel request
              </Button>
            )}
            <Button
              variant="outlined"
              color="error"
              disabled={deciding}
              onClick={() => setRejecting(request)}
            >
              Reject
            </Button>
            <Button
              variant="contained"
              color="success"
              disabled={deciding}
              onClick={() => setApproving(request)}
            >
              Approve
            </Button>
          </Box>
        )}
      </Box>

      <SectionCard title="Request">
        <MetaGrid>
          <MetaCell label="Type">{CLOUD_REQUEST_TYPE_LABELS[request.type]}</MetaCell>
          <MetaCell label={request.target.kind === "organization" ? "Organization" : "User"}>
            <Link component={RouterLink} to={targetPath} state={{ from: here, fromState: location.state }}>
              {targetName.data ?? request.target.id}
            </Link>
            {targetName.data ? (
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", fontFamily: "monospace" }}>
                {request.target.id}
              </Typography>
            ) : (
              !targetName.isLoading && (
                <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                  {request.target.kind === "organization" ? "Handle" : "Email"} not available from WSO2 Cloud
                </Typography>
              )
            )}
          </MetaCell>
          <MetaCell label="Requested by">{request.requestedBy}</MetaCell>
          <MetaCell label="Requested">{formatDateTime(request.requestedOn)}</MetaCell>
          {!pending && (
            <>
              <MetaCell label={request.status === "approved" ? (appliedByRequester ? "Applied by" : "Approved by") : "Rejected by"}>
                {request.resolvedBy ?? "—"}
              </MetaCell>
              <MetaCell label={request.status === "approved" ? (appliedByRequester ? "Applied" : "Approved") : "Rejected"}>
                {formatDateTime(request.resolvedOn)}
              </MetaCell>
            </>
          )}
        </MetaGrid>
        {request.reason && (
          <MetaCell
            label={
              request.type === "upgrade_organization"
                ? "Note"
                : request.type === "raise_ai_credit_limit"
                  ? "Ticket and reason"
                  : "Reason for the request"
            }
          >
            <Box component="span" sx={{ whiteSpace: "pre-wrap" }}>
              {request.reason}
            </Box>
          </MetaCell>
        )}
        {request.remark && (
          <MetaCell label="Reason for rejecting">
            <Box component="span" sx={{ whiteSpace: "pre-wrap" }}>
              {request.remark}
            </Box>
          </MetaCell>
        )}
      </SectionCard>

      <SectionCard
        title={
          pending ? "What changes when approved" : request.status === "rejected" ? "Requested changes" : "What it changed"
        }
      >
        {request.type === "upgrade_organization" ? (
          <UpgradeDetails request={request} />
        ) : request.type === "raise_ai_credit_limit" ? (
          <CreditLimitDetails request={request} />
        ) : (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
            <Typography variant="body2">{REQUEST_EFFECTS[request.type]}</Typography>
            {request.status !== "rejected" && (
              <Alert severity="info" variant="outlined">
                {pending ? NOT_CARRIED_OUT_PENDING : NOT_CARRIED_OUT_APPROVED}
              </Alert>
            )}
          </Box>
        )}
      </SectionCard>

      {request.upgrade?.kind === "customer" && <SalesforceLinkCard request={request} />}

      <RejectRequestDialog request={rejecting} onClose={() => setRejecting(null)} />
      <ApproveRequestDialog request={approving} onClose={() => setApproving(null)} />
      <CancelRequestDialog
        request={cancelling}
        onClose={() => setCancelling(null)}
        onCancelled={() => navigate(backTo.path, { state: backTo.state })}
      />
    </Box>
  );
}

function regionLabel(region: string | undefined): string {
  if (!region) return "—";
  const label = CLOUD_REGION_LABELS[region as CloudRegion];
  return label ? `${label} (${region})` : region;
}

/**
 * A customer upgrade's Salesforce link: once approved, its organisation is
 * linked to the customer's account in Salesforce. A link that failed does not
 * undo the upgrade; it can be tried again here (the backend allows WSO2 Cloud
 * approvers and admins).
 */
function SalesforceLinkCard({ request }: { request: CloudRequest }): JSX.Element {
  const link = useLinkCloudRequestSalesforce();
  const status = request.upgrade?.salesforceLink;
  const retry = (label: string) => (
    <Button variant="outlined" size="small" disabled={link.isPending} onClick={() => link.mutate(request.id)}>
      {label}
    </Button>
  );
  let body: JSX.Element;
  if (request.status === "pending") {
    body = (
      <Typography variant="body2">
        Not applied yet. When an approver approves this upgrade, the organization is linked in Salesforce to account{" "}
        {request.upgrade?.salesforceAccountId}.
      </Typography>
    );
  } else if (request.status === "rejected") {
    body = <Typography variant="body2">Rejected, so Salesforce was not changed.</Typography>;
  } else if (status?.status === "linked") {
    body = (
      <Alert severity="success" variant="outlined">
        Linked in Salesforce to account {request.upgrade?.salesforceAccountId}
        {status.linkedOn ? ` on ${formatDateTime(status.linkedOn)}` : ""}.
      </Alert>
    );
  } else if (status?.status === "failed") {
    body = (
      <Alert severity="error" action={retry("Retry")}>
        The upgrade was applied, but linking the organization in Salesforce failed. {status.error}
      </Alert>
    );
  } else {
    body = (
      <Alert severity="warning" action={retry("Link now")}>
        The upgrade was applied, but the organization is not linked in Salesforce yet.
      </Alert>
    );
  }
  return (
    <SectionCard title="Salesforce">
      {body}
      {link.isError && <Alert severity="error">{link.error.message}</Alert>}
    </SectionCard>
  );
}

/**
 * What an AI credit raise asks WSO2 Cloud's billing for: the allowance before
 * (as the requester saw it) and after, and until when. Approving it replaces
 * any override the organisation has.
 */
function CreditLimitDetails({ request }: { request: CloudRequest }): JSX.Element {
  const credit = request.creditLimit;
  if (!credit) {
    return <Typography variant="body2">This request names no allowance.</Typography>;
  }
  const rows: SettingRow[] = [
    {
      label: "Monthly AI credit allowance",
      before: credit.previousLimit !== undefined ? credit.previousLimit.toLocaleString("en-US") : "—",
      value: credit.limit.toLocaleString("en-US"),
      changed: credit.previousLimit !== credit.limit,
    },
    { label: "Until", value: `${formatDate(credit.expiresOn)} (end of day, UTC)` },
    { label: "Plan", value: credit.planCode ?? "—" },
    { label: "WSO2 Cloud region", value: regionLabel(credit.region) },
  ];
  return <SettingsTable rows={rows} applied={request.status === "approved"} />;
}

/**
 * What an upgrade asks WSO2 Cloud for: the subscription it moves, the plan
 * before and after, and how it is billed. "Before" is the plan the
 * subscription had when the request was raised. The billing account is
 * created by the approval, so it shows only once there is one.
 */
function UpgradeDetails({ request }: { request: CloudRequest }): JSX.Element {
  const upgrade = request.upgrade;
  if (!upgrade) {
    return <Typography variant="body2">This upgrade names no subscription or plan.</Typography>;
  }
  const planChanged = upgrade.previousPlanCode !== upgrade.planCode;
  const rows: SettingRow[] = [
    { label: "Product", value: upgrade.product ?? "—" },
    { label: "Subscription", value: upgrade.subscriptionId },
    { label: "Plan", before: upgrade.previousPlanCode ?? "—", value: upgrade.planCode, changed: planChanged },
    { label: "Billing", value: "Wire transfer" },
    {
      label: "Upgrade kind",
      value:
        upgrade.kind === "customer" ? "Customer" : upgrade.kind === "internal" ? "Internal" : "Not recorded (treated as internal)",
    },
    ...(upgrade.kind === "customer"
      ? [
          { label: "Salesforce account", value: upgrade.salesforceAccountId ?? "—" },
          // Absent on a customer upgrade raised before projects were recorded: its link names the account only.
          { label: "Salesforce project", value: upgrade.salesforceProjectId ?? "Not recorded" },
        ]
      : []),
    { label: "WSO2 Cloud region", value: regionLabel(upgrade.region) },
    // Absent on an upgrade raised before it was recorded: WSO2 Cloud ran the term one year from the upgrade.
    { label: "Contract end", value: upgrade.contractEnd ? formatDate(upgrade.contractEnd) : "Not recorded" },
    {
      label: "Billing account",
      value: upgrade.billingAccountId ?? (request.status === "pending" ? "Created when approved" : "—"),
    },
  ];

  return <SettingsTable rows={rows} applied={request.status === "approved"} />;
}

type SettingRow = { label: string; before?: string; value: string; changed?: boolean };

/** The settings a request changes, before (when it was requested) and after. */
function SettingsTable({ rows, applied }: { rows: SettingRow[]; applied: boolean }): JSX.Element {
  return (
    <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
      <TableContainer>
        <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
          <TableHead>
            <TableRow sx={{ bgcolor: "action.hover" }}>
              <TableCell>Setting</TableCell>
              <TableCell>When requested</TableCell>
              <TableCell>Requested</TableCell>
            </TableRow>
          </TableHead>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.label}>
                <TableCell>{row.label}</TableCell>
                <TableCell sx={{ maxWidth: 240, overflowWrap: "anywhere" }}>{row.before ?? ""}</TableCell>
                <TableCell sx={{ maxWidth: 320, fontWeight: row.changed ? 600 : undefined, overflowWrap: "anywhere" }}>
                  {row.value}
                  {row.changed && (
                    <Typography component="span" variant="caption" color="text.secondary" sx={{ ml: 1 }}>
                      {/* Only an approved request changed anything; a pending or rejected one only asked for it. */}
                      {applied ? "changed" : "requested"}
                    </Typography>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableContainer>
    </Box>
  );
}
