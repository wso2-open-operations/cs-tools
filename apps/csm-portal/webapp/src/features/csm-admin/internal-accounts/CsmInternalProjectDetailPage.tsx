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
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Skeleton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  Tooltip,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { ArrowLeft, Pencil, Plus } from "@wso2/oxygen-ui-icons-react";
import { useState, type FormEvent, type JSX } from "react";
import { useNavigate, useParams } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import AuditIconAction from "@features/csm-admin/audit-log/AuditIconAction";
import { useGetProject } from "@features/csm-projects/api/useGetProject";
import { useSearchProjectContacts } from "@features/csm-projects/api/useSearchProjectContacts";
import {
  useInviteInternalContact,
  useRemoveInternalContact,
  useUpdateInternalContactRoles,
} from "@features/csm-admin/internal-accounts/useInternalAccounts";
import { isPlausibleEmail } from "@features/csm-users/utils/isPlausibleEmail";

const ROWS_PER_PAGE_OPTIONS = [10, 20, 50];

function InviteDialog({
  projectId,
  onClose,
}: {
  projectId: string;
  onClose: () => void;
}): JSX.Element {
  const [email, setEmail] = useState("");
  const [isAdmin, setIsAdmin] = useState(false);
  const { mutate, isPending, error } = useInviteInternalContact(projectId);
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    mutate(
      {
        email: email.trim(),
        roles: isAdmin ? ["Portal user", "Admin"] : ["Portal user"],
      },
      { onSuccess: onClose },
    );
  };
  return (
    <Dialog open onClose={isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <Box component="form" onSubmit={submit}>
        <DialogTitle>Add user</DialogTitle>
        <DialogContent dividers>
          <Stack spacing={2}>
            <Typography variant="body2" color="text.secondary">
              Only addresses in the allowed internal domains are accepted. Nothing goes to Salesforce.
            </Typography>
            {error && (
              <Alert severity="error">
                {error.message || "Failed to add the user."}
              </Alert>
            )}
            <TextField
              label="Email"
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              disabled={isPending}
              autoFocus
              required
            />
            <FormControlLabel
              control={
                <Checkbox
                  checked={isAdmin}
                  onChange={(e) => setIsAdmin(e.target.checked)}
                  disabled={isPending}
                />
              }
              label="Also an admin of this project"
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={onClose} disabled={isPending}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            disabled={isPending || !isPlausibleEmail(email.trim())}
          >
            Add user
          </Button>
        </DialogActions>
      </Box>
    </Dialog>
  );
}

/** The list shows a role as PORTAL_USER, SECURITY_CONTACT, ADMIN; a write takes "Portal user", "Security Contact", "Admin". */
const ROLE_WRITE_LABELS: Record<string, string> = {
  PORTAL_USER: "Portal user",
  SECURITY_CONTACT: "Security Contact",
  LEAD: "Lead",
  ADMIN: "Admin",
};

function normalizeRole(role: string): string {
  return role.trim().toUpperCase().replace(/[\s-]+/g, "_");
}

/** Whether the roles a contact holds include Admin. */
function holdsAdmin(roles: readonly string[] | undefined): boolean {
  return (roles ?? []).some((role) => normalizeRole(role) === "ADMIN");
}

/**
 * The roles to send when Admin is switched on or off: everything the person
 * already holds that the toggle does not manage (Security Contact, Lead) is kept,
 * Portal user is always present and Admin follows the toggle.
 */
function rolesToSave(held: readonly string[] | undefined, isAdmin: boolean): string[] {
  const out = new Set<string>(["PORTAL_USER"]);
  for (const role of held ?? []) {
    const key = normalizeRole(role);
    if (key !== "ADMIN" && key in ROLE_WRITE_LABELS) out.add(key);
  }
  if (isAdmin) out.add("ADMIN");
  return [...out].map((key) => ROLE_WRITE_LABELS[key]);
}

/** Edit a person's roles. Portal user is always held; the only choice is Admin. */
function EditDialog({
  projectId,
  email,
  heldRoles,
  onClose,
}: {
  projectId: string;
  email: string;
  heldRoles: readonly string[];
  onClose: () => void;
}): JSX.Element {
  const initiallyAdmin = holdsAdmin(heldRoles);
  const [isAdmin, setIsAdmin] = useState(initiallyAdmin);
  const { mutate, isPending, error } = useUpdateInternalContactRoles(projectId);
  return (
    <Dialog open onClose={isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <DialogTitle>Edit user</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={2}>
          <Typography variant="body2">
            Roles for {email} on this project. Every user keeps the Portal user role. Nothing goes
            to Salesforce.
          </Typography>
          {error && <Alert severity="error">{error.message || "Failed to update the roles."}</Alert>}
          <FormControlLabel
            control={
              <Checkbox
                checked={isAdmin}
                onChange={(e) => setIsAdmin(e.target.checked)}
                disabled={isPending}
              />
            }
            label="Also an admin of this project"
          />
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={isPending}>
          Cancel
        </Button>
        <Button
          variant="contained"
          disabled={isPending || isAdmin === initiallyAdmin}
          onClick={() =>
            mutate(
              { email, roles: rolesToSave(heldRoles, isAdmin) },
              { onSuccess: onClose },
            )
          }
        >
          Save
        </Button>
      </DialogActions>
    </Dialog>
  );
}

function RemoveDialog({
  projectId,
  email,
  onClose,
}: {
  projectId: string;
  email: string;
  onClose: () => void;
}): JSX.Element {
  const { mutate, isPending, error } = useRemoveInternalContact(projectId);
  return (
    <Dialog open onClose={isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <DialogTitle>Deactivate user</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={2}>
          <Typography variant="body2">
            Deactivate {email} on this project? They lose access to its cases and details in the
            Customer Portal. You can add them again later.
          </Typography>
          {error && <Alert severity="error">{error.message || "Failed to deactivate the user."}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={isPending}>
          Cancel
        </Button>
        <Button
          color="error"
          variant="contained"
          disabled={isPending}
          onClick={() => mutate(email, { onSuccess: onClose })}
        >
          Deactivate
        </Button>
      </DialogActions>
    </Dialog>
  );
}

/** One internal project: the people on it, and a way to invite another. */
export default function CsmInternalProjectDetailPage(): JSX.Element {
  const { accountId = "", projectId = "" } = useParams<{
    accountId: string;
    projectId: string;
  }>();
  const navigate = useNavigate();
  const [inviting, setInviting] = useState(false);
  const [removing, setRemoving] = useState<string | null>(null);
  const [editing, setEditing] = useState<{ email: string; roles: readonly string[] } | null>(null);
  const project = useGetProject(projectId);
  const contacts = useSearchProjectContacts(projectId);
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(20);
  const all = contacts.data ?? [];
  const rows = all.slice(page * rowsPerPage, (page + 1) * rowsPerPage);

  return (
    <Stack spacing={2}>
      <Button
        variant="text"
        size="small"
        startIcon={<ArrowLeft size={16} />}
        onClick={() => navigate(`/admin/internal-accounts/${accountId}`)}
        sx={{ alignSelf: "flex-start" }}
      >
        {project.data?.account?.name ?? "Account"}
      </Button>

      {project.isError ? (
        <QueryErrorState
          message={project.error instanceof Error && project.error.message.trim() ? project.error.message : "Failed to load the project."}
          error={project.error}
          onRetry={() => void project.refetch()}
        />
      ) : project.isLoading ? (
        <Skeleton variant="text" width={240} height={40} />
      ) : project.data === null ? (
        <Alert severity="warning">This project was not found.</Alert>
      ) : (
        <Stack direction="row" alignItems="center" justifyContent="space-between">
          <Box>
            <Typography variant="h5">{project.data?.name}</Typography>
            <Typography variant="body2" color="text.secondary">
              {project.data?.key} · Internal App Support
            </Typography>
          </Box>
          <Button variant="contained" startIcon={<Plus size={16} />} onClick={() => setInviting(true)}>
            Add user
          </Button>
        </Stack>
      )}

      <Typography variant="h6">Users</Typography>
      {contacts.isError ? (
        <QueryErrorState
          message={contacts.error instanceof Error && contacts.error.message.trim() ? contacts.error.message : "Failed to load the contacts."}
          error={contacts.error}
          onRetry={() => void contacts.refetch()}
        />
      ) : contacts.isLoading ? (
        <Skeleton variant="rounded" height={160} />
      ) : (
        <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
          <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>Name</TableCell>
                  <TableCell>Email</TableCell>
                  <TableCell>Status</TableCell>
                  <TableCell>Roles</TableCell>
                  <TableCell align="right" />
                </TableRow>
              </TableHead>
              <TableBody>
                {rows.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={5}>
                      <Typography variant="body2" color="text.secondary">
                        No users yet. Add one to give them access.
                      </Typography>
                    </TableCell>
                  </TableRow>
                )}
                {rows.map((contact) => (
                  <TableRow key={contact.email ?? contact.id}>
                    <TableCell>{contact.name || "—"}</TableCell>
                    <TableCell>{contact.email ?? "—"}</TableCell>
                    <TableCell>{contact.registrationState ?? "—"}</TableCell>
                    <TableCell>
                      <Stack direction="row" spacing={0.5} flexWrap="wrap">
                        {(contact.roles ?? []).map((role) => (
                          <Chip key={role} size="small" variant="outlined" label={role} />
                        ))}
                      </Stack>
                    </TableCell>
                    <TableCell align="right">
                      {contact.email && contact.registrationState !== "DEACTIVATED" && (
                        <Stack direction="row" spacing={0.5} alignItems="center" justifyContent="flex-end">
                          <AuditIconAction
                            label="Edit"
                            ariaLabel={`Edit ${contact.email}`}
                            icon={<Pencil size={16} />}
                            onClick={() =>
                              setEditing({ email: contact.email ?? "", roles: contact.roles ?? [] })
                            }
                          />
                          <Tooltip title="Deactivate contact from this project">
                            <Chip
                              size="small"
                              color="error"
                              variant="outlined"
                              label="Deactivate"
                              onClick={() => setRemoving(contact.email ?? null)}
                            />
                          </Tooltip>
                        </Stack>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>
          <TablePagination
            component="div"
            count={all.length}
            page={page}
            onPageChange={(_, next) => setPage(next)}
            rowsPerPage={rowsPerPage}
            rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
            onRowsPerPageChange={(e) => {
              setRowsPerPage(Number(e.target.value));
              setPage(0);
            }}
          />
        </Box>
      )}

      {editing && (
        <EditDialog
          projectId={projectId}
          email={editing.email}
          heldRoles={editing.roles}
          onClose={() => setEditing(null)}
        />
      )}
      {removing && (
        <RemoveDialog projectId={projectId} email={removing} onClose={() => setRemoving(null)} />
      )}
      {inviting && <InviteDialog projectId={projectId} onClose={() => setInviting(false)} />}
    </Stack>
  );
}
