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
  FormControl,
  FormControlLabel,
  FormLabel,
  MenuItem,
  Radio,
  RadioGroup,
  Skeleton,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { SALESFORCE_ACCOUNT_ID_PATTERN } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import {
  type CloudSalesforceAccount,
  type CloudSalesforceStatus,
  type CloudUpgradeKind,
} from "@features/csm-wso2-cloud/types/wso2Cloud";
import {
  customerUpgradeAccount,
  projectLabel,
  projectTakenBy,
} from "@features/csm-wso2-cloud/utils/salesforceProjects";

export interface SalesforceUpgradeSectionProps {
  /** The organisation's Salesforce record and account. */
  status: CloudSalesforceStatus | undefined;
  statusLoading: boolean;
  /** True when Salesforce is not connected (only an internal upgrade can be raised). */
  notConnected: boolean;
  statusFailed: boolean;
  /** The kind chosen when the organisation's own account has no active subscription; unused otherwise. */
  kind: CloudUpgradeKind | undefined;
  onKindChange: (kind: CloudUpgradeKind) => void;
  /** The account a customer upgrade uses: the organisation's own, else the one checked, when it has an active subscription. */
  customerAccount: CloudSalesforceAccount | undefined;
  /** The account ID typed in when the organisation's own account has no active subscription. */
  accountInput: string;
  onAccountInputChange: (value: string) => void;
  onCheck: () => void;
  /** The account the ID last checked names: undefined until checked, null when Salesforce has none. */
  checked: CloudSalesforceAccount | null | undefined;
  checking: boolean;
  checkFailed: boolean;
  /** The organisation being upgraded: a project linked to another organisation cannot be chosen. */
  organizationId: string;
  /** The project the organisation is linked to, as chosen or preselected. */
  projectId: string | undefined;
  /** True when the organisation's Salesforce record already has this project, so it cannot be changed. */
  projectFixed: boolean;
  /** The record's project when it cannot be offered here: the upgrade cannot link another one. */
  recordProjectUnavailable?: string;
  onProjectChange: (projectId: string) => void;
}

function accountName(account: CloudSalesforceAccount): string {
  return account.name ? `${account.name} (${account.id})` : account.id;
}

/** What Salesforce says about the organisation today, and what that means for the upgrade. */
function RecordSummary({ status }: { status: CloudSalesforceStatus }): JSX.Element {
  const account = status.account;
  if (!account?.hasActiveSubscription) {
    const why = !status.record
      ? "This organization has no Salesforce record yet"
      : !account
        ? "This organization has a Salesforce record, but it is not under an account"
        : `This organization is in Salesforce under ${accountName(account)}, which has no active subscription`;
    return (
      <Alert severity="info" variant="outlined">
        {why}. For a customer upgrade, enter the customer&apos;s Salesforce account ID and check it: it needs an
        active subscription. Otherwise raise an internal upgrade.
      </Alert>
    );
  }
  return (
    <Alert severity="success" variant="outlined">
      <Typography variant="body2">
        In Salesforce under {accountName(account)}, which has an active subscription, so this is a customer
        upgrade.
      </Typography>
      <ActiveOpportunities account={account} />
    </Alert>
  );
}

/** The result of checking an account ID. */
function CheckResult({ checked }: { checked: CloudSalesforceAccount | null }): JSX.Element {
  if (checked === null) {
    return <Alert severity="error">Salesforce has no account with this ID.</Alert>;
  }
  if (!checked.hasActiveSubscription) {
    return (
      <Alert severity="error">
        {accountName(checked)} has no active subscription. A customer upgrade needs one: ask the account manager to
        set it up in Salesforce, or raise an internal upgrade.
      </Alert>
    );
  }
  return (
    <Alert severity="success" variant="outlined">
      <Typography variant="body2">
        {accountName(checked)} has an active subscription.
      </Typography>
      <ActiveOpportunities account={checked} />
    </Alert>
  );
}

function ActiveOpportunities({ account }: { account: CloudSalesforceAccount }): JSX.Element {
  return (
    <Box component="ul" sx={{ m: 0, mt: 0.5, pl: 2.5 }}>
      {account.activeOpportunities.map((o) => (
        <li key={o.id}>
          <Typography variant="body2">
            {o.name ?? o.id}
            {o.endDate ? `, ends ${o.endDate}` : ""}
          </Typography>
        </li>
      ))}
    </Box>
  );
}

/** The account ID field and its Check, for when the organisation's own account has no active subscription. */
function AccountCheck(props: SalesforceUpgradeSectionProps): JSX.Element {
  const { accountInput, checked } = props;
  const wellFormed = SALESFORCE_ACCOUNT_ID_PATTERN.test(accountInput.trim());
  return (
    <>
      <Box sx={{ display: "flex", gap: 1, alignItems: "flex-start" }}>
        <TextField
          size="small"
          label="Salesforce account ID"
          value={accountInput}
          onChange={(e) => props.onAccountInputChange(e.target.value)}
          error={accountInput.trim() !== "" && !wellFormed}
          helperText="15 or 18 characters, starting with 001."
          sx={{ maxWidth: 320, flex: 1 }}
          slotProps={{ htmlInput: { maxLength: 18 } }}
        />
        <Button variant="outlined" onClick={props.onCheck} disabled={!wellFormed || props.checking} sx={{ mt: 0.25 }}>
          Check
        </Button>
      </Box>
      {props.checking ? (
        <Skeleton variant="rounded" height={40} />
      ) : props.checkFailed ? (
        <Alert severity="error">Could not check this account in Salesforce. Try again later.</Alert>
      ) : checked !== undefined ? (
        <CheckResult checked={checked} />
      ) : null}
    </>
  );
}

/**
 * The account's project the organisation is linked to. A project has at most
 * one organisation, so one linked to another organisation is listed but
 * cannot be chosen.
 */
function ProjectPicker(props: {
  account: CloudSalesforceAccount;
  organizationId: string;
  projectId: string | undefined;
  fixed: boolean;
  recordProjectUnavailable?: string;
  /**
   * False when the organisation's own account has an active subscription: the form then
   * allows only a customer upgrade, so the way out is fixing Salesforce, not an internal upgrade.
   */
  internalOffered: boolean;
  onChange: (projectId: string) => void;
}): JSX.Element {
  const { account, organizationId } = props;
  const wayOut = props.internalOffered
    ? "or raise an internal upgrade."
    : "then come back: with an active subscription on its own account, this organization can only have a customer upgrade.";
  if (props.recordProjectUnavailable) {
    return (
      <Alert severity="error">
        This organization&apos;s Salesforce record is already linked to project {props.recordProjectUnavailable}, which
        cannot be chosen from {accountName(account)}&apos;s projects here (it may belong to another account, or be linked
        to another organization). A customer upgrade cannot link the organization to a different project: ask the
        account manager to correct the record in Salesforce, {wayOut}
      </Alert>
    );
  }
  const anyFree = account.projects.some((p) => !projectTakenBy(p, organizationId));
  if (!anyFree) {
    return (
      <Alert severity="error">
        {account.projects.length === 0
          ? `${accountName(account)} has no projects in Salesforce.`
          : `Every project of ${accountName(account)} is already linked to another organization.`}{" "}
        A customer upgrade links the organization to one: ask the account manager to set one up in Salesforce,{" "}
        {wayOut}
      </Alert>
    );
  }
  return (
    <TextField
      select
      required
      size="small"
      label="Salesforce project"
      value={props.projectId ?? ""}
      onChange={(e) => props.onChange(e.target.value)}
      disabled={props.fixed}
      helperText={
        props.fixed
          ? "This organization is already linked to this project in Salesforce."
          : "The organization is linked to this project. A project has one organization."
      }
      sx={{ maxWidth: 480 }}
    >
      {account.projects.map((p) => {
        const takenBy = projectTakenBy(p, organizationId);
        return (
          <MenuItem key={p.id} value={p.id} disabled={!!takenBy}>
            {projectLabel(p)}
            {takenBy ? `, linked to ${takenBy}` : ""}
          </MenuItem>
        );
      })}
    </TextField>
  );
}

/**
 * The Salesforce half of an upgrade. An organisation under a Salesforce
 * account with an active subscription is a customer upgrade, with no choice,
 * linked to that account and one of its projects once applied. When its own
 * account has none (the organisation may sit under a default account while
 * the customer pays through another), the kind is chosen: a customer upgrade
 * needs the customer's account ID entered and checked (one with an active
 * subscription); an internal upgrade needs nothing and never touches
 * Salesforce. The backend checks the account again when the request is raised
 * and when it is approved, so this is guidance, not the gate.
 */
export default function SalesforceUpgradeSection(props: SalesforceUpgradeSectionProps): JSX.Element {
  const { status, statusLoading, notConnected, statusFailed } = props;
  const account = props.customerAccount;
  const ownAccount = customerUpgradeAccount(status);

  return (
    <>
      {statusLoading ? (
        <Skeleton variant="rounded" height={40} />
      ) : notConnected ? (
        <Alert severity="info" variant="outlined">
          Salesforce is not connected yet, so only an internal upgrade can be raised.
        </Alert>
      ) : statusFailed ? (
        <Alert severity="warning" variant="outlined">
          Could not read this organization&apos;s Salesforce record. For a customer upgrade, enter the customer&apos;s
          Salesforce account ID and check it.
        </Alert>
      ) : status ? (
        <RecordSummary status={status} />
      ) : null}

      {!statusLoading && !ownAccount && (
        <FormControl required>
          <FormLabel id="upgrade-kind-label">Upgrade kind</FormLabel>
          <RadioGroup
            aria-labelledby="upgrade-kind-label"
            value={props.kind ?? ""}
            onChange={(e) => props.onKindChange(e.target.value as CloudUpgradeKind)}
          >
            <FormControlLabel
              value="customer"
              disabled={notConnected}
              control={<Radio size="small" />}
              label="Customer upgrade: the customer's Salesforce account, with an active subscription"
            />
            <FormControlLabel
              value="internal"
              control={<Radio size="small" />}
              label="Internal upgrade: Salesforce is not checked or changed"
            />
          </RadioGroup>
        </FormControl>
      )}

      {!statusLoading && !ownAccount && props.kind === "customer" && <AccountCheck {...props} />}

      {account && (
        <ProjectPicker
          account={account}
          organizationId={props.organizationId}
          projectId={props.projectId}
          fixed={props.projectFixed}
          recordProjectUnavailable={props.recordProjectUnavailable}
          internalOffered={!ownAccount}
          onChange={props.onProjectChange}
        />
      )}
    </>
  );
}
