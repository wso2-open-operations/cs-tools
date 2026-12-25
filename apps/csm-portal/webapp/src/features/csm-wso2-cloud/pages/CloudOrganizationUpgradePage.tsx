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
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Link,
  MenuItem,
  Skeleton,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { Link as RouterLink, useLocation, useParams } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { useNavTransition } from "@hooks/useNavTransition";
import { useGetCloudOrganization } from "@features/csm-wso2-cloud/api/useGetCloudOrganization";
import { useGetPendingCloudRequests } from "@features/csm-wso2-cloud/api/useGetCloudRequests";
import { useGetCloudPlans } from "@features/csm-wso2-cloud/api/useGetCloudPlans";
import { useGetCloudRegions } from "@features/csm-wso2-cloud/api/useGetCloudRegions";
import { useGetCloudSubscriptions } from "@features/csm-wso2-cloud/api/useGetCloudSubscriptions";
import {
  useGetCloudOrganizationSalesforce,
  useGetSalesforceAccount,
} from "@features/csm-wso2-cloud/api/useGetCloudSalesforce";
import SalesforceUpgradeSection from "@features/csm-wso2-cloud/components/SalesforceUpgradeSection";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { usePostCloudRequest } from "@features/csm-wso2-cloud/api/usePostCloudRequest";
import {
  BackButton,
  SectionCard,
} from "@features/csm-wso2-cloud/components/Wso2CloudCommon";
import { WSO2_CLOUD_BASE } from "@features/csm-wso2-cloud/config/wso2CloudNavItems";
import { backTarget } from "@features/csm-wso2-cloud/utils/searchState";
import { subscriptionBlockedReason } from "@features/csm-wso2-cloud/utils/subscriptions";
import { customerUpgradeAccount, pickUpgradeProject } from "@features/csm-wso2-cloud/utils/salesforceProjects";
import { contractEndProblem, suggestContractEnd } from "@features/csm-wso2-cloud/utils/contractEnd";
import { errorStatus } from "@features/csm-wso2-cloud/utils/errorStatus";
import {
  CLOUD_REGION_LABELS,
  CLOUD_REGIONS,
  type CloudOrganization,
  type CloudRegion,
  type CloudUpgradeKind,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * Upgrade one of an organisation's subscriptions to an Enterprise plan billed
 * by wire transfer. An internal upgrade is raised for someone else to approve;
 * nothing changes in WSO2 Cloud until then. A customer upgrade raised by
 * someone who may approve requests is applied by the backend at once (creates
 * the billing account, changes the plan, links the organisation in
 * Salesforce); raised by anyone else it waits for an approver. Either way the
 * page then opens the request.
 *
 * The region comes first: WSO2 Cloud runs a billing API per region, so the
 * subscriptions are read from, and the upgrade applied through, the region the
 * organisation is in. It is prefilled from the organisation's Salesforce record
 * when it has one, and preselected when this environment has a single region.
 *
 * An organisation under a Salesforce account with an active subscription is a
 * customer upgrade, with no choice. The org page's Upgrade button checks the
 * subscription and opens this page with the kind it found (`upgradeKind` in
 * the navigation state), used until the record is read here. When the
 * organisation's own account has none (it may sit under a default account
 * while the customer pays through another), the kind is chosen: a customer
 * upgrade enters and checks the customer's account ID, an internal one needs
 * nothing. Once applied, the backend links the organisation to that account
 * and project in Salesforce.
 */
export default function CloudOrganizationUpgradePage(): JSX.Element {
  const { organizationId } = useParams<{ organizationId: string }>();
  const navigate = useNavTransition();
  const location = useLocation();
  const backTo = backTarget(location.state, `${WSO2_CLOUD_BASE}/organizations/${organizationId}`);
  const goBack = () => navigate(backTo.path, { state: backTo.state });
  const { data: org, isLoading, isError, error, refetch } = useGetCloudOrganization(organizationId);

  const back = <BackButton onClick={goBack} />;

  if (isLoading) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Skeleton variant="rounded" height={320} />
      </Box>
    );
  }
  // A failed read is not a missing organisation: say it failed and offer a retry.
  if (isError) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <QueryErrorState
          message={error?.message || "Failed to load the organization."}
          error={error}
          onRetry={() => void refetch()}
        />
      </Box>
    );
  }
  if (!org) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Typography variant="h5">Organization not found</Typography>
      </Box>
    );
  }

  // Keyed on the organisation so the form starts empty for each one.
  return <UpgradeForm key={org.id} org={org} back={back} goBack={goBack} />;
}

function UpgradeForm({
  org,
  back,
  goBack,
}: {
  org: CloudOrganization;
  back: JSX.Element;
  goBack: () => void;
}): JSX.Element {
  const navigate = useNavTransition();
  const location = useLocation();
  const checkedKind = (location.state as { upgradeKind?: CloudUpgradeKind } | undefined)?.upgradeKind;
  const post = usePostCloudRequest();
  const { canApproveWso2CloudRequests } = usePortalAccess();
  // An approver's customer upgrade is applied as soon as it is confirmed, so it is confirmed first.
  const [confirming, setConfirming] = useState(false);
  // A pending upgrade of this organisation: one raised earlier, or a customer upgrade that could not be
  // applied and was left pending (the requests are read again after every submit). Another cannot be raised
  // until it is decided or cancelled, so the form says where it is instead of letting the submit be refused.
  const requests = useGetPendingCloudRequests("organization", org.id);
  const pendingUpgrade = requests.data?.find((r) => r.type === "upgrade_organization");
  const regions = useGetCloudRegions();
  const plans = useGetCloudPlans();
  const [subscriptionId, setSubscriptionId] = useState("");
  // Sent as the request's reason: WSO2 Cloud gets it in the plan change's notes.
  const [note, setNote] = useState("");
  const [planCode, setPlanCode] = useState("");

  // Salesforce. Each choice is undefined until the user makes it, and reads
  // what the organisation's Salesforce record says until then.
  const salesforce = useGetCloudOrganizationSalesforce(org.id);
  const salesforceNotConnected = errorStatus(salesforce.error) === 503;
  const recordRegion = CLOUD_REGIONS.find((r) => r === salesforce.data?.record?.region?.toLowerCase());
  const [regionChoice, setRegionChoice] = useState<CloudRegion>();
  const [projectChoice, setProjectChoice] = useState<string>();
  // The region the organisation is in: chosen, else its Salesforce record's (when this
  // environment has it), else the only region there is.
  const availableRegions = regions.data ?? [];
  const recordRegionHere = recordRegion && availableRegions.includes(recordRegion) ? recordRegion : undefined;
  const region =
    regionChoice ?? recordRegionHere ?? (availableRegions.length === 1 ? availableRegions[0] : undefined);
  const regionFromRecord = !regionChoice && !!recordRegionHere;
  // With no regions WSO2 Cloud is not connected: the subscriptions call says so.
  const subscriptions = useGetCloudSubscriptions(
    org.id,
    region,
    regions.isSuccess && (availableRegions.length === 0 || !!region),
  );
  // A customer upgrade uses the account the organisation is under, when its subscription is
  // active; else the customer's account entered and checked here, when its is.
  const ownAccount = customerUpgradeAccount(salesforce.data);
  // Chosen only when the organisation's own account has no active subscription.
  const [kindChoice, setKindChoice] = useState<CloudUpgradeKind>();
  const [accountInput, setAccountInput] = useState("");
  const [checkedId, setCheckedId] = useState<string>();
  const checkedAccount = useGetSalesforceAccount(ownAccount ? undefined : checkedId);
  const enteredAccount = checkedAccount.data?.hasActiveSubscription ? checkedAccount.data : undefined;
  const customerAccount = ownAccount ?? (kindChoice === "customer" ? enteredAccount : undefined);
  // Customer when the organisation's own account has a subscription, else what is chosen; until
  // the record is read, what the Upgrade button's check found.
  const kind: CloudUpgradeKind | undefined = ownAccount
    ? "customer"
    : salesforce.isSuccess || salesforce.isError
      ? kindChoice
      : checkedKind;
  // The project the organisation is linked to: its Salesforce record's project is fixed.
  const project = customerAccount
    ? pickUpgradeProject({
        projects: customerAccount.projects,
        organizationId: org.id,
        choice: projectChoice,
        // The record's project belongs to the organisation's own account only.
        recordProjectId: ownAccount ? salesforce.data?.record?.projectId : undefined,
      })
    : { fixed: false };
  // An internal upgrade waits for the page's own read of the record: until then the kind is only
  // the Upgrade button's check, and a subscription found by this read makes it a customer upgrade.
  const salesforceSettled = salesforce.isSuccess || salesforce.isError;
  const salesforceReady =
    (kind === "internal" && salesforceSettled) ||
    (kind === "customer" && !!customerAccount && !!project.projectId);

  // The contract's last day, sent to WSO2 Cloud with the upgrade. Starts as the customer's
  // active opportunity's end date, else one year from today, until the user changes it.
  // Refreshed on submit, so a form left open past midnight (UTC) is checked against the new day.
  const [today, setToday] = useState(() => new Date());
  const suggestedEnd = suggestContractEnd(kind === "customer" ? customerAccount : undefined, today);
  const [contractEndChoice, setContractEndChoice] = useState<string>();
  const contractEnd = contractEndChoice ?? suggestedEnd.value;
  const contractEndError = contractEndProblem(contractEnd, today);

  const notConnected = errorStatus(subscriptions.error) === 503;
  const notInRegion = errorStatus(subscriptions.error) === 404;
  const subs = subscriptions.data ?? [];
  const subscription = subs.find((s) => s.id === subscriptionId);
  // The plans of the chosen subscription's product, without the one it is already on.
  const productPlans = subscription
    ? (plans.data?.[subscription.product] ?? []).filter((p) => p.code !== subscription.planCode)
    : [];
  // The chosen plan must still be offered: the plans are read again while the
  // form is open, and one taken off the list would only be refused on submit.
  const canSubmit =
    !!region &&
    !!subscription &&
    !subscriptionBlockedReason(subscription) &&
    productPlans.some((p) => p.code === planCode) &&
    salesforceReady &&
    !contractEndError &&
    !pendingUpgrade &&
    !post.isPending;

  const chooseSubscription = (id: string) => {
    setSubscriptionId(id);
    setPlanCode("");
  };

  // Another region is another billing API: the subscriptions start again.
  const chooseRegion = (r: CloudRegion) => {
    setRegionChoice(r);
    chooseSubscription("");
  };

  const plan = productPlans.find((p) => p.code === planCode);
  const chosenProject = customerAccount?.projects.find((p) => p.id === project.projectId);

  // Applied at once, so confirmed first. Everything else waits for an approver.
  const appliesNow = kind === "customer" && canApproveWso2CloudRequests;
  const handleSubmit = () => {
    if (!subscription || !region) return;
    const now = new Date();
    if (contractEndProblem(contractEnd, now)) {
      setToday(now); // shows the problem against today; the chosen end is kept
      return;
    }
    if (appliesNow) setConfirming(true);
    else submit();
  };

  const submit = () => {
    if (!subscription || !region) return;
    post.mutate(
      {
        type: "upgrade_organization",
        target: { kind: "organization", id: org.id, label: org.handle },
        reason: note,
        upgrade: {
          product: subscription.product,
          subscriptionId: subscription.id,
          planCode,
          previousPlanCode: subscription.planCode || undefined,
          kind: kind as CloudUpgradeKind,
          salesforceAccountId: kind === "customer" ? customerAccount?.id : undefined,
          salesforceProjectId: kind === "customer" ? project.projectId : undefined,
          region,
          contractEnd,
        },
      },
      {
        onSuccess: (created) =>
          navigate(
            kind === "customer"
              ? `${WSO2_CLOUD_BASE}/requests/${created.id}`
              : `${WSO2_CLOUD_BASE}/requests?tab=mine`,
          ),
        onSettled: () => setConfirming(false),
      },
    );
  };

  const pendingLink = pendingUpgrade && (
    <Link component={RouterLink} to={`${WSO2_CLOUD_BASE}/requests/${pendingUpgrade.id}`}>
      {pendingUpgrade.number}
    </Link>
  );

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5, maxWidth: 880 }}>
      {back}

      <Box>
        <Typography variant="h5">Upgrade {org.handle}</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ fontFamily: "monospace" }}>
          {org.id}
        </Typography>
      </Box>

      {regions.isLoading ? (
        <Skeleton variant="rounded" height={96} />
      ) : regions.isError ? (
        <Alert severity="error">Could not load this environment's WSO2 Cloud regions. Try again later.</Alert>
      ) : availableRegions.length > 0 ? (
        <SectionCard title="WSO2 Cloud region">
          <TextField
            select
            required
            size="small"
            label="Region"
            value={region ?? ""}
            onChange={(e) => chooseRegion(e.target.value as CloudRegion)}
            disabled={availableRegions.length === 1}
            helperText={
              availableRegions.length === 1
                ? "This environment has one WSO2 Cloud region."
                : regionFromRecord
                  ? "From the organization's Salesforce record. Change it if that is wrong."
                  : "Where the organization runs. The upgrade goes through this region's WSO2 Cloud, and the region is saved on its Salesforce record."
            }
            sx={{ maxWidth: 480 }}
          >
            {availableRegions.map((r) => (
              <MenuItem key={r} value={r}>
                {CLOUD_REGION_LABELS[r]} ({r})
              </MenuItem>
            ))}
          </TextField>
          {/* Not locked: Salesforce's region was picked by hand once and can be wrong. A wrong choice cannot do
              harm (the org is not found there, so nothing loads), and only a successful upgrade updates Salesforce. */}
          {recordRegionHere && region && region !== recordRegionHere && (
            <Alert severity="warning" sx={{ mt: 1.5, maxWidth: 640 }}>
              The organization&apos;s Salesforce record says {CLOUD_REGION_LABELS[recordRegionHere]} ({recordRegionHere}).
              With {CLOUD_REGION_LABELS[region]} ({region}), the upgrade only goes ahead if the organization is really
              there, and a customer upgrade then updates its Salesforce record to {region}.
            </Alert>
          )}
        </SectionCard>
      ) : null}

      <SectionCard title="Subscription">
        <Typography variant="body2" color="text.secondary">
          Moves one product subscription to an Enterprise plan billed by wire transfer.{" "}
          {canApproveWso2CloudRequests
            ? "A customer upgrade is applied straight away; an internal one waits until another person approves it."
            : "It is applied once an approver approves it."}
        </Typography>
        {regions.isLoading || subscriptions.isLoading ? (
          <Skeleton variant="rounded" height={40} sx={{ maxWidth: 480 }} />
        ) : availableRegions.length > 0 && !region ? (
          <Alert severity="info" variant="outlined">
            Choose the organization&apos;s WSO2 Cloud region to load its subscriptions.
          </Alert>
        ) : notInRegion ? (
          <Alert severity="warning">{subscriptions.error?.message}</Alert>
        ) : notConnected ? (
          <Alert severity="info" variant="outlined">
            WSO2 Cloud is not connected yet, so this organization's subscriptions cannot be loaded and no
            upgrade can be raised.
          </Alert>
        ) : subscriptions.isError ? (
          <Alert severity="error">Could not load this organization's subscriptions. Try again later.</Alert>
        ) : subs.length === 0 ? (
          <Alert severity="info" variant="outlined">
            This organization has no subscriptions to upgrade.
          </Alert>
        ) : (
          <>
            <TextField
              select
              required
              size="small"
              label="Subscription"
              value={subscriptionId}
              onChange={(e) => chooseSubscription(e.target.value)}
              helperText={subscription ? (subscriptionBlockedReason(subscription) ?? " ") : " "}
              error={!!subscription && !!subscriptionBlockedReason(subscription)}
              sx={{ maxWidth: 480 }}
            >
              {subs.map((s) => (
                <MenuItem key={s.id} value={s.id}>
                  {s.product}: {s.planCode || "no plan"} ({s.status})
                </MenuItem>
              ))}
            </TextField>
            <TextField
              select
              required
              size="small"
              label="Enterprise plan"
              value={planCode}
              onChange={(e) => setPlanCode(e.target.value)}
              disabled={!subscription || productPlans.length === 0}
              error={plans.isError}
              helperText={
                // "None configured" only once the plans were read; a failed read is said below.
                subscription && plans.isSuccess && productPlans.length === 0
                  ? `No Enterprise plans are configured for ${subscription.product}.`
                  : " "
              }
              sx={{ maxWidth: 480 }}
            >
              {productPlans.map((p) => (
                <MenuItem key={p.code} value={p.code}>
                  {p.label === p.code ? p.code : `${p.label} (${p.code})`}
                </MenuItem>
              ))}
            </TextField>
            {plans.isError && (
              <Alert
                severity="error"
                sx={{ maxWidth: 480 }}
                action={
                  <Button color="inherit" size="small" onClick={() => void plans.refetch()}>
                    Try again
                  </Button>
                }
              >
                Couldn't load the Enterprise plans{plans.error?.message ? `: ${plans.error.message}` : "."}
              </Alert>
            )}
            <TextField
              size="small"
              label="Note"
              value={note}
              onChange={(e) => setNote(e.target.value)}
              multiline
              minRows={2}
              helperText="Optional: a ticket or Salesforce reference. Sent to WSO2 Cloud with this request's number, so leave out personal data such as emails."
              slotProps={{ htmlInput: { maxLength: 2000 } }}
            />
          </>
        )}
      </SectionCard>

      <SectionCard title="Salesforce">
        <SalesforceUpgradeSection
          status={salesforce.data}
          statusLoading={salesforce.isLoading}
          notConnected={salesforceNotConnected}
          statusFailed={salesforce.isError && !salesforceNotConnected}
          kind={kindChoice}
          onKindChange={setKindChoice}
          customerAccount={customerAccount}
          accountInput={accountInput}
          onAccountInputChange={(value) => {
            setAccountInput(value);
            setCheckedId(undefined);
            setProjectChoice(undefined);
          }}
          onCheck={() => {
            const id = accountInput.trim();
            // Checking the same ID again retries it: setting an unchanged ID starts no new read.
            if (id === checkedId && checkedAccount.isError) void checkedAccount.refetch();
            else setCheckedId(id);
          }}
          checked={checkedId ? checkedAccount.data : undefined}
          checking={!!checkedId && checkedAccount.isFetching}
          checkFailed={!!checkedId && checkedAccount.isError}
          organizationId={org.id}
          projectId={project.projectId}
          projectFixed={project.fixed}
          recordProjectUnavailable={project.recordProjectUnavailable}
          onProjectChange={setProjectChoice}
        />
      </SectionCard>

      <SectionCard title="Contract">
        <TextField
          required
          type="date"
          size="small"
          label="Contract end"
          value={contractEnd}
          onChange={(e) => setContractEndChoice(e.target.value)}
          error={!!contractEndError}
          helperText={
            contractEndError ??
            (contractEndChoice === undefined
              ? suggestedEnd.fromSalesforce
                ? "From the customer's active Salesforce opportunity. Change it if the contract ends on another day."
                : "One year from today. Change it to the last day of the contract."
              : "The last day of the contract. WSO2 Cloud keeps the Enterprise plan until then.")
          }
          slotProps={{ inputLabel: { shrink: true } }}
          sx={{ maxWidth: 480 }}
        />
      </SectionCard>

      {post.isError && (
        <Alert severity="error">
          {post.error.message}
          {pendingUpgrade && (
            <>
              {" "}
              The upgrade is now pending as {pendingLink}: open it to approve it again or cancel it.
            </>
          )}
        </Alert>
      )}
      {pendingUpgrade && !post.isError && (
        <Alert severity="info" variant="outlined">
          This organization already has a pending upgrade, {pendingLink}. Open it to approve or cancel it before
          raising another.
        </Alert>
      )}

      <Box sx={{ display: "flex", gap: 1, justifyContent: "flex-end" }}>
        <Button onClick={goBack} disabled={post.isPending}>
          Cancel
        </Button>
        <Button variant="contained" onClick={handleSubmit} disabled={!canSubmit}>
          {appliesNow ? "Upgrade now" : "Submit for approval"}
        </Button>
      </Box>

      <Dialog open={confirming} onClose={() => !post.isPending && setConfirming(false)} maxWidth="sm" fullWidth>
        <DialogTitle>Upgrade {org.handle || org.id} now?</DialogTitle>
        <DialogContent sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
          <Typography variant="body2">
            This is applied in WSO2 Cloud straight away, with no second approver, and the organization is linked to the
            project in Salesforce.
          </Typography>
          <Box component="dl" sx={{ display: "grid", gridTemplateColumns: "auto 1fr", columnGap: 2, rowGap: 0.75, m: 0 }}>
            {[
              ["Account", customerAccount ? `${customerAccount.name ?? "Unnamed account"} (${customerAccount.id})` : "—"],
              ["Project", chosenProject ? `${chosenProject.name ?? chosenProject.key ?? "Unnamed project"} (${chosenProject.id})` : "—"],
              ["Subscription", subscription ? `${subscription.product}: ${subscription.planCode || "no plan"}` : "—"],
              ["New plan", plan ? (plan.label === plan.code ? plan.code : `${plan.label} (${plan.code})`) : planCode],
              ["Region", region ? `${CLOUD_REGION_LABELS[region]} (${region})` : "—"],
              ["Contract end", contractEnd],
            ].map(([label, value]) => (
              <Box key={label} sx={{ display: "contents" }}>
                <Typography component="dt" variant="body2" color="text.secondary">
                  {label}
                </Typography>
                <Typography component="dd" variant="body2" sx={{ m: 0, overflowWrap: "anywhere" }}>
                  {value}
                </Typography>
              </Box>
            ))}
          </Box>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirming(false)} disabled={post.isPending}>
            Go back
          </Button>
          <Button variant="contained" onClick={submit} disabled={post.isPending}>
            {post.isPending ? "Upgrading…" : "Upgrade now"}
          </Button>
        </DialogActions>
      </Dialog>
    </Box>
  );
}
