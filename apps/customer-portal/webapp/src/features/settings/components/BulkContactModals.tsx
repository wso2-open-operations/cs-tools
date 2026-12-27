// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License. You may obtain a copy of the License
// at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on
// an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import { useCallback, useState, type JSX } from "react";
import {
  Button,
  Checkbox,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  IconButton,
  Typography,
} from "@wso2/oxygen-ui";
import { X } from "@wso2/oxygen-ui-icons-react";
import {
  INTERNAL_APP_ALLOWED_ROLE_IDS,
  INTERNAL_APP_ROLES_HINT,
} from "@features/settings/constants/settingsConstants";

const BULK_ROLES = [
  { id: "admin" as const, label: "Admin", description: "Full administrative privileges and user management" },
  { id: "lead" as const, label: "Lead", description: "A portal user who can escalate an issue beyond level 3" },
  { id: "portal" as const, label: "Portal User", description: "Can log in to and access the Support Portal" },
  { id: "security" as const, label: "Security Contact", description: "Receives security bulletins and critical security announcements" },
];

type BulkRoleId = (typeof BULK_ROLES)[number]["id"];

/** The four role flags the bulk request carries. */
export interface BulkRoleFlags {
  isCsAdmin: boolean;
  isLead: boolean;
  isPortalUser: boolean;
  isSecurityContact: boolean;
}

interface BulkRolesModalProps {
  open: boolean;
  /** How many contacts will get these roles. */
  count: number;
  isInternalApp?: boolean;
  isSubmitting?: boolean;
  onClose: () => void;
  onSubmit: (flags: BulkRoleFlags) => void;
}

/**
 * Admin-only modal that sets the same roles on several contacts. The chosen
 * roles replace each contact's roles, so at least one must be ticked: a bulk
 * edit never strips everyone's roles at once.
 *
 * @param {BulkRolesModalProps} props - Modal props.
 * @returns {JSX.Element} The modal.
 */
export function BulkRolesModal({
  open,
  count,
  isInternalApp = false,
  isSubmitting = false,
  onClose,
  onSubmit,
}: BulkRolesModalProps): JSX.Element {
  const [selected, setSelected] = useState<ReadonlySet<BulkRoleId>>(new Set());

  const handleClose = useCallback(() => {
    if (isSubmitting) return;
    setSelected(new Set());
    onClose();
  }, [isSubmitting, onClose]);

  const toggle = (id: BulkRoleId) =>
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  const handleSave = () => {
    const isLead = selected.has("lead");
    onSubmit({
      isCsAdmin: selected.has("admin"),
      isLead,
      isPortalUser: selected.has("portal") || isLead,
      isSecurityContact: selected.has("security"),
    });
  };

  return (
    <Dialog
      open={open}
      onClose={handleClose}
      maxWidth="sm"
      fullWidth
      aria-labelledby="bulk-roles-modal-title"
      slotProps={{ paper: { sx: { position: "relative" } } }}
    >
      <IconButton
        aria-label="Close"
        size="small"
        onClick={handleClose}
        disabled={isSubmitting}
        sx={{ position: "absolute", right: 8, top: 8, zIndex: 1 }}
      >
        <X size={18} />
      </IconButton>
      <DialogTitle id="bulk-roles-modal-title">Change Roles</DialogTitle>
      <DialogContent>
        <Typography color="text.secondary" sx={{ mb: 1.5 }}>
          The roles you tick replace the current roles of the {count} selected{" "}
          {count === 1 ? "user" : "users"}.
        </Typography>
        {isInternalApp && (
          <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 1 }}>
            {INTERNAL_APP_ROLES_HINT}
          </Typography>
        )}
        {BULK_ROLES.map((role) => (
          <FormControlLabel
            key={role.id}
            sx={{ alignItems: "flex-start", mx: 0, width: "100%" }}
            control={
              <Checkbox
                size="small"
                checked={selected.has(role.id)}
                disabled={
                  isSubmitting ||
                  (isInternalApp && !INTERNAL_APP_ALLOWED_ROLE_IDS.includes(role.id))
                }
                onChange={() => toggle(role.id)}
              />
            }
            label={
              <>
                <Typography variant="body2" sx={{ fontWeight: 500 }}>
                  {role.label}
                </Typography>
                <Typography variant="caption" color="text.secondary">
                  {role.description}
                </Typography>
              </>
            }
          />
        ))}
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2 }}>
        <Button variant="outlined" onClick={handleClose} disabled={isSubmitting}>
          Cancel
        </Button>
        <Button
          variant="contained"
          color="warning"
          onClick={handleSave}
          disabled={isSubmitting || selected.size === 0}
          startIcon={isSubmitting ? <CircularProgress size={16} color="inherit" /> : undefined}
        >
          {isSubmitting ? "Saving..." : "Save Changes"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}

interface BulkRemoveModalProps {
  open: boolean;
  count: number;
  isRemoving?: boolean;
  onClose: () => void;
  onConfirm: () => void;
}

/**
 * Confirmation before removing several users from the project.
 *
 * @param {BulkRemoveModalProps} props - Modal props.
 * @returns {JSX.Element} The confirmation modal.
 */
export function BulkRemoveModal({
  open,
  count,
  isRemoving = false,
  onClose,
  onConfirm,
}: BulkRemoveModalProps): JSX.Element {
  return (
    <Dialog
      open={open}
      onClose={() => {
        if (!isRemoving) onClose();
      }}
      maxWidth="sm"
      fullWidth
      aria-labelledby="bulk-remove-modal-title"
    >
      <DialogTitle id="bulk-remove-modal-title">Remove Users</DialogTitle>
      <DialogContent>
        <Typography color="text.secondary">
          Are you sure you want to remove <strong>{count}</strong> selected{" "}
          {count === 1 ? "user" : "users"} from this project?
        </Typography>
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2 }}>
        <Button variant="outlined" onClick={onClose} disabled={isRemoving}>
          Cancel
        </Button>
        <Button
          variant="contained"
          color="error"
          onClick={onConfirm}
          disabled={isRemoving}
          startIcon={isRemoving ? <CircularProgress size={16} color="inherit" /> : undefined}
        >
          {isRemoving ? "Removing..." : "Yes, Remove"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
