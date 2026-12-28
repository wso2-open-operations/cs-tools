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
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Typography,
} from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { usePatchUser } from "@features/csm-users/api/usePatchUser";

export interface SetUserActiveDialogProps {
  open: boolean;
  onClose: () => void;
  userId: string;
  userEmail: string;
  /** true to activate the user, false to deactivate them. The caller fixes it
   * when the dialog opens: the profile refreshes after a successful change, and
   * an action derived from the refreshed profile would flip while this is open. */
  activate: boolean;
}

/**
 * Confirms, then activates or deactivates a user via `PATCH /users/{id}` with
 * `{active}` (`usePatchUser`) — the backend sets `user.is_active`. An inactive
 * user is refused by the access paths that read that flag (Customer Portal,
 * direct user-token callers), but a staff member's own CSM Portal calls are
 * resolved without reading it, which the dialog says. Admin only
 * (`usePortalAccess().canSetUserActive`, the backend enforces the same
 * `PermAdmin` gate), and never offered on the signed-in admin's own profile
 * (`UserProfilePage.tsx`; the backend refuses it regardless). It changes the
 * platform record only: the person's Asgardeo account is untouched, so this
 * does not sign them out of anything.
 *
 * The caller keys the component that owns this dialog's `open` state by
 * `user.id`, so a success/error message from one user's confirmation cannot
 * still be showing after switching to another user's profile.
 */
export default function SetUserActiveDialog({
  open,
  onClose,
  userId,
  userEmail,
  activate,
}: SetUserActiveDialogProps): JSX.Element {
  const { mutate, isPending, error, isSuccess, reset } = usePatchUser();

  const handleClose = (): void => {
    if (isPending) return;
    reset();
    onClose();
  };

  const handleConfirm = (): void => {
    mutate({ id: userId, patch: { active: activate } });
  };

  const verb = activate ? "activate" : "deactivate";

  return (
    <Dialog open={open} onClose={handleClose} maxWidth="xs" fullWidth>
      <DialogTitle>{activate ? "Activate this user" : "Deactivate this user"}</DialogTitle>
      <DialogContent>
        {error && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {error.message || `Failed to ${verb} this user.`}
          </Alert>
        )}
        {isSuccess && (
          <Alert severity="success" sx={{ mb: 2 }}>
            {userEmail} is now {activate ? "active" : "inactive"}.
          </Alert>
        )}
        {!isSuccess && (
          <Typography variant="body2" color="text.secondary">
            {activate ? (
              <>
                This lets <strong>{userEmail}</strong> use the platform again, with the access
                they had before.
              </>
            ) : (
              <>
                <strong>{userEmail}</strong> will be refused by the services that check this flag
                (for example the Customer Portal) until they are activated again. This does not
                remove a staff member's CSM Portal access. Their roles and project records are
                kept, and their sign-in account is not changed.
              </>
            )}
          </Typography>
        )}
      </DialogContent>
      <DialogActions>
        <Button type="button" color="inherit" onClick={handleClose} disabled={isPending}>
          {isSuccess ? "Close" : "Cancel"}
        </Button>
        {!isSuccess && (
          <Button
            type="button"
            variant="contained"
            color={activate ? "primary" : "error"}
            onClick={handleConfirm}
            disabled={isPending}
            loading={isPending}
          >
            {activate ? "Activate" : "Deactivate"}
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}
