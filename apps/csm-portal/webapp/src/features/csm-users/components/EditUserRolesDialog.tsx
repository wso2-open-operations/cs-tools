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
  Checkbox,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  FormGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { useMemo, useState, type FormEvent, type JSX } from "react";
import { useGetGrantableRoles } from "@features/csm-users/api/useGetGrantableRoles";
import { usePatchUserRoles } from "@features/csm-users/api/usePatchUserRoles";
import { grantableRoleLabel } from "@features/csm-users/utils/grantableRoleLabels";

export interface EditUserRolesDialogProps {
  open: boolean;
  onClose: () => void;
  userId: string;
  /** Portal role keys this user holds (`user.csmPlatformRoles`) — the
   * checkboxes start from these, so unticking one revokes it and ticking an
   * unheld one grants it. */
  currentRoles: string[];
}

/**
 * Edits an existing user's portal roles (`PATCH /users/{id}/roles`) — the
 * `UserProfilePage.tsx` counterpart to `AddUserDialog.tsx`'s "Portal roles"
 * section at creation time, for an admin who needs to grant or revoke a role
 * after the fact. Reuses the same `GET /roles/grantable` list and
 * `grantableRoleLabel` mapping.
 *
 * The checkboxes show the roles the user holds as ticked. Only what changed
 * is sent — newly ticked keys as `add`, newly unticked ones as `remove` — so
 * a role the user holds that this dialog can't list is never touched, and
 * the dialog can grant and revoke in one save.
 *
 * Shown unconditionally (not gated behind `usePortalAccess` on this
 * frontend) per this app's standing "show the action, let the backend
 * reject" norm (see this app's own `CLAUDE.md`) — the backend's `PermAdmin`
 * gate on this route is the real boundary, same as it is for `GET
 * /roles/grantable` itself.
 */
export default function EditUserRolesDialog({
  open,
  onClose,
  userId,
  currentRoles,
}: EditUserRolesDialogProps): JSX.Element {
  // Only the boxes the admin has toggled, as the state they want. A box not
  // in here shows what the user holds now, so the dialog follows the profile
  // query when a save refreshes it.
  const [desired, setDesired] = useState<Record<string, boolean>>({});
  const { mutate, isPending, error, data, reset } = usePatchUserRoles();
  const {
    data: grantableRoles,
    isLoading: grantableRolesLoading,
    isError: grantableRolesErrored,
    refetch: refetchGrantableRoles,
  } = useGetGrantableRoles(open);

  const currentRoleSet = useMemo(() => new Set(currentRoles), [currentRoles]);
  const isChecked = (key: string): boolean => desired[key] ?? currentRoleSet.has(key);

  // Keys whose box now differs from what the user holds. Limited to the
  // grantable list: a held role outside it has no box and can't be changed.
  const { toAdd, toRemove } = useMemo(() => {
    const add: string[] = [];
    const remove: string[] = [];
    for (const role of grantableRoles ?? []) {
      const want = desired[role.key];
      if (want === undefined || want === currentRoleSet.has(role.key)) continue;
      (want ? add : remove).push(role.key);
    }
    return { toAdd: add, toRemove: remove };
  }, [grantableRoles, desired, currentRoleSet]);

  const toggleRole = (key: string, checked: boolean): void => {
    setDesired((prev) => ({ ...prev, [key]: checked }));
  };

  const handleClose = (): void => {
    if (isPending) return;
    setDesired({});
    reset();
    onClose();
  };

  const handleSubmit = (e: FormEvent<HTMLFormElement>): void => {
    e.preventDefault();
    if (toAdd.length === 0 && toRemove.length === 0) return;
    mutate(
      {
        userId,
        add: toAdd.length > 0 ? toAdd : undefined,
        remove: toRemove.length > 0 ? toRemove : undefined,
      },
      {
        onSuccess: (result) => {
          // Only drop the changes that actually went through, so a partial
          // failure leaves the failed boxes as they were for a quick retry.
          const done = new Set([...result.added, ...result.removed]);
          setDesired((prev) => Object.fromEntries(Object.entries(prev).filter(([key]) => !done.has(key))));
        },
      },
    );
  };

  const changesSummary = data
    ? [
        data.added.length > 0 ? `Granted: ${data.added.map(grantableRoleLabel).join(", ")}` : null,
        data.removed.length > 0 ? `Revoked: ${data.removed.map(grantableRoleLabel).join(", ")}` : null,
      ]
        .filter((part): part is string => part !== null)
        .join("; ")
    : "";

  return (
    <Dialog open={open} onClose={handleClose} maxWidth="xs" fullWidth>
      <DialogTitle>Edit portal roles</DialogTitle>
      <Box component="form" onSubmit={handleSubmit} noValidate>
        <DialogContent>
          <Box sx={{ display: "flex", flexDirection: "column", gap: 2, pt: 0.5 }}>
            {error && (
              <Alert severity="error">{error.message || "Failed to update the portal roles."}</Alert>
            )}
            {data && data.failed && data.failed.length > 0 && (
              <Alert severity="warning">
                {changesSummary ? `${changesSummary}; ` : "Nothing changed; "}
                failed: {data.failed.map(grantableRoleLabel).join(", ")}.
              </Alert>
            )}
            {data && (!data.failed || data.failed.length === 0) && changesSummary && (
              <Alert severity="success">{changesSummary}.</Alert>
            )}
            {grantableRolesLoading && (
              <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                <CircularProgress size={16} />
                <Typography variant="body2" color="text.secondary">
                  Loading portal roles…
                </Typography>
              </Box>
            )}
            {grantableRolesErrored && (
              <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                <Typography variant="body2" color="error">
                  Failed to load portal roles.
                </Typography>
                <Button type="button" size="small" onClick={() => refetchGrantableRoles()}>
                  Retry
                </Button>
              </Box>
            )}
            {grantableRoles && grantableRoles.length === 0 && !grantableRolesLoading && (
              <Typography variant="body2" color="text.secondary">
                No grantable portal roles are configured in this deployment.
              </Typography>
            )}
            {grantableRoles && grantableRoles.length > 0 && (
              <FormGroup>
                {grantableRoles.map((role) => (
                  <FormControlLabel
                    key={role.key}
                    control={
                      <Checkbox
                        checked={isChecked(role.key)}
                        onChange={(e) => toggleRole(role.key, e.target.checked)}
                        disabled={isPending}
                      />
                    }
                    label={grantableRoleLabel(role.key)}
                  />
                ))}
              </FormGroup>
            )}
          </Box>
        </DialogContent>
        <DialogActions>
          <Button type="button" color="inherit" onClick={handleClose} disabled={isPending}>
            Close
          </Button>
          <Button
            type="submit"
            variant="contained"
            disabled={(toAdd.length === 0 && toRemove.length === 0) || isPending}
            loading={isPending}
          >
            Save
          </Button>
        </DialogActions>
      </Box>
    </Dialog>
  );
}
