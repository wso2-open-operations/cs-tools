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

import { Alert, Box, Chip, Link, Skeleton, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { Link as RouterLink, useLocation, useParams } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { useNavTransition } from "@hooks/useNavTransition";
import { useGetPendingCloudRequests } from "@features/csm-wso2-cloud/api/useGetCloudRequests";
import { useGetCloudTargetName } from "@features/csm-wso2-cloud/api/useGetCloudTargetName";
import { useGetCloudUser } from "@features/csm-wso2-cloud/api/useGetCloudUser";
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
import { backTarget, type ReturnState } from "@features/csm-wso2-cloud/utils/searchState";
import {
  CLOUD_REQUEST_TYPE_LABELS,
  type CloudRequestType,
  type CloudUser,
  type NewCloudRequest,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

const NOT_AVAILABLE_YET = "Not available from WSO2 Cloud yet";

/** What the Ops portal showed per user; WSO2 Cloud's Directory API gives none of it. */
const UNAVAILABLE_LABELS = ["Username", "Created", "Locked", "Disabled", "Last sign-in", "Failed sign-in attempts"];

interface PendingAction {
  request: NewCloudRequest;
  title: string;
  body: string;
  confirmLabel: string;
  reasonRequired: boolean;
}

/** As in the Ops portal, locking or disabling someone needs a reason. */
const REASON_REQUIRED: ReadonlySet<CloudRequestType> = new Set(["lock_user", "disable_user"]);

function userAction(
  user: CloudUser,
  type: CloudRequestType,
  title: string,
  body: string,
  confirmLabel: string,
): PendingAction {
  const name = user.email || user.id;
  return {
    request: {
      type,
      target: { kind: "user", id: user.id, label: name },
    },
    title,
    body,
    confirmLabel,
    reasonRequired: REASON_REQUIRED.has(type),
  };
}

/** The user's organisation, by its handle when the Directory API gives it, else its id. */
function OrganizationChip({ id, region, returnState }: { id: string; region?: string; returnState: ReturnState }): JSX.Element {
  const { data: handle } = useGetCloudTargetName({ kind: "organization", id }, region);
  return (
    <Chip
      size="small"
      variant="outlined"
      label={handle || id}
      clickable
      component={RouterLink}
      to={`${WSO2_CLOUD_BASE}/organizations/${id}`}
      state={returnState}
    />
  );
}

/**
 * One user, as WSO2 Cloud's Directory API describes them: their email and organisation.
 * Their account status is not in that API, so it reads "Not available" and every action
 * (lock, unlock, disable, enable, delete) is offered: each only saves a request, and no
 * WSO2 Cloud API carries one out yet.
 */
export default function CloudUserDetailPage(): JSX.Element {
  const { userId } = useParams<{ userId: string }>();
  // Keyed on the user, so moving to another one (the route does not remount on a param
  // change) never keeps an open dialog or "request raised" note for the previous user.
  return <UserDetail key={userId} />;
}

function UserDetail(): JSX.Element {
  const { userId } = useParams<{ userId: string }>();
  const navigate = useNavTransition();
  const location = useLocation();
  const backTo = backTarget(location.state, `${WSO2_CLOUD_BASE}/users`);
  const here = `${location.pathname}${location.search}`;

  const { data: user, isLoading, isError, error } = useGetCloudUser(userId);
  const { data: pending = [] } = useGetPendingCloudRequests("user", user?.id);
  const [action, setAction] = useState<PendingAction | null>(null);
  const [raised, setRaised] = useState(false);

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
        <QueryErrorState message={error?.message || "Failed to load the user."} error={error} />
      </Box>
    );
  }

  if (!user) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {back}
        <Typography variant="h5">User not found</Typography>
        <Typography variant="body2" color="text.secondary">
          No WSO2 Cloud user has the ID <code>{userId}</code>.
        </Typography>
      </Box>
    );
  }

  const name = user.email || user.id;
  const ask = (type: CloudRequestType, title: string, body: string, confirmLabel: string) =>
    setAction(userAction(user, type, title, `${body} ${NOT_CARRIED_OUT_PENDING}`, confirmLabel));

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
      {back}

      <Box>
        <Typography variant="h5">{name}</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ fontFamily: "monospace" }}>
          {user.id}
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
          Waiting for approval: {pending.map((r) => CLOUD_REQUEST_TYPE_LABELS[r.type]).join(", ")}.
        </Alert>
      )}

      <SectionCard title="User details">
        <MetaGrid>
          <MetaCell label="User ID" mono>
            {user.id}
          </MetaCell>
          <MetaCell label="Email">{user.email || "—"}</MetaCell>
          <MetaCell label="Organization">
            {user.organizationId ? (
              // fromState: Back from the organization returns here with this page's own way back to the search.
              <OrganizationChip
                id={user.organizationId}
                region={user.region}
                returnState={{ from: here, fromState: location.state }}
              />
            ) : (
              "—"
            )}
          </MetaCell>
          <MetaCell label="Region">{user.region ? user.region.toUpperCase() : "—"}</MetaCell>
          {UNAVAILABLE_LABELS.map((label) => (
            <MetaCell key={label} label={label}>
              <Typography component="span" variant="body2" color="text.secondary">
                {NOT_AVAILABLE_YET}
              </Typography>
            </MetaCell>
          ))}
        </MetaGrid>
      </SectionCard>

      <DangerZone
        actions={[
          {
            title: "Lock user",
            description: "Once locked, the user can no longer sign in.",
            buttonLabel: "Lock",
            onClick: () => ask("lock_user", `Lock ${name}?`, "This saves a request to stop the user signing in.", "Request lock"),
          },
          {
            title: "Unlock user",
            description: "Lets a locked user sign in again.",
            buttonLabel: "Unlock",
            onClick: () => ask("unlock_user", `Unlock ${name}?`, "This saves a request to let the user sign in again.", "Request unlock"),
          },
          {
            title: "Disable user",
            description: "Once disabled, the user cannot access the system.",
            buttonLabel: "Disable",
            onClick: () => ask("disable_user", `Disable ${name}?`, "This saves a request to take the user's access away.", "Request disable"),
          },
          {
            title: "Enable user",
            description: "Gives a disabled user access to the system again.",
            buttonLabel: "Enable",
            onClick: () => ask("enable_user", `Enable ${name}?`, "This saves a request to give the user access again.", "Request enable"),
          },
          {
            title: "Delete user",
            description: "Removes the user and their membership of every organization.",
            buttonLabel: "Delete",
            onClick: () =>
              ask("delete_user", `Delete ${name}?`, "This saves a request to remove the user from every organization they belong to.", "Request deletion"),
          },
        ]}
      />

      <ConfirmRequestDialog
        request={action?.request ?? null}
        title={action?.title ?? ""}
        body={action?.body ?? ""}
        confirmLabel={action?.confirmLabel ?? ""}
        reasonRequired={action?.reasonRequired ?? false}
        onClose={() => setAction(null)}
        onRaised={() => {
          setAction(null);
          setRaised(true);
        }}
      />
    </Box>
  );
}
