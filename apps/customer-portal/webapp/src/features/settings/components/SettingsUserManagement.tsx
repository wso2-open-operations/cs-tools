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
// software distributed under the License is distributed on
// an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import { useState, useMemo, useCallback, type JSX } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ApiQueryKeys } from "@constants/apiConstants";
import {
  Box,
  Button,
  Checkbox,
  Chip,
  CircularProgress,
  Grid,
  IconButton,
  InputAdornment,
  Paper,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Tooltip,
  Typography,
  alpha,
  colors,
  useTheme,
} from "@wso2/oxygen-ui";
import {
  Mail,
  PencilLine,
  Plus,
  RefreshCw,
  Search,
  Shield,
  Trash2,
  X,
} from "@wso2/oxygen-ui-icons-react";
import useGetProjectContacts from "@features/settings/api/useGetProjectContacts";
import { usePostProjectContact } from "@features/settings/api/usePostProjectContact";
import { useDeleteProjectContact } from "@features/settings/api/useDeleteProjectContact";
import { usePatchProjectContact } from "@features/settings/api/usePatchProjectContact";
import { useResendProjectContactInvitation } from "@features/settings/api/useResendProjectContactInvitation";
import {
  BULK_CONTACTS_MAX,
  usePostBulkProjectContacts,
  type BulkContactsRequest,
  type BulkContactsResponse,
} from "@features/settings/api/usePostBulkProjectContacts";
import {
  NULL_PLACEHOLDER,
  ROLE_CONFIG,
  SETTINGS_USER_ADD_BUTTON_LABEL,
  SETTINGS_USER_BULK_ERROR,
  SETTINGS_USER_BULK_MAX_TOOLTIP,
  SETTINGS_USER_BULK_RESEND_UNAVAILABLE,
  SETTINGS_USER_BULK_ROLES_UNAVAILABLE,
  SETTINGS_USER_DISMISS_TOOLTIP,
  SETTINGS_USER_EDIT_TOOLTIP,
  SETTINGS_USER_EMPTY_MESSAGE,
  SETTINGS_USER_INVITE_ALREADY_RUNNING,
  SETTINGS_USER_ADDING_NOTICE,
  SETTINGS_USER_ADD_SUCCESS,
  SETTINGS_USER_INVITE_SUCCESS,
  SETTINGS_USER_INVITING_NOTICE,
  SETTINGS_USER_SYSTEM_USER_ADD_SUCCESS,
  SETTINGS_USER_PAGE_SIZE,
  SETTINGS_USER_PENDING_PROCESSING_TOOLTIP,
  SETTINGS_USER_PENDING_STATUS,
  SETTINGS_USER_REMOVE_ERROR,
  SETTINGS_USER_REMOVE_SUCCESS,
  SETTINGS_USER_REMOVE_TOOLTIP,
  SETTINGS_USER_RESEND_ERROR,
  SETTINGS_USER_RESEND_SUCCESS,
  SETTINGS_USER_RESEND_TOOLTIP,
  SETTINGS_USER_NO_ROLE_LABEL,
  SETTINGS_USER_RETRY_TOOLTIP,
  SETTINGS_USER_SYSTEM_USER_PENDING_PROCESSING_TOOLTIP,
  SETTINGS_USER_SYSTEM_USER_RETRY_TOOLTIP,
  SETTINGS_USER_ROLE_PERMISSIONS_TITLE,
  SETTINGS_USER_SEARCH_PLACEHOLDER,
  SETTINGS_USER_SECURITY_UPDATE_SUCCESS,
  SETTINGS_USER_TABLE_HEADERS,
  SETTINGS_USER_UPDATE_ERROR,
} from "@features/settings/constants/settingsConstants";
import ErrorIndicator from "@components/error-indicator/ErrorIndicator";
import ListPagination from "@components/list-view/ListPagination";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useSuccessBanner } from "@context/success-banner/SuccessBannerContext";
import AddUserModal from "./AddUserModal";
import {
  BulkRemoveModal,
  BulkRolesModal,
  type BulkRoleFlags,
} from "./BulkContactModals";
import EditUserModal from "./EditUserModal";
import RemoveUserModal from "./RemoveUserModal";
import ResendInvitationModal from "./ResendInvitationModal";
import {
  usePendingInvites,
  type PendingInvite,
} from "@features/settings/hooks/usePendingInvites";
import {
  getAvatarColor,
  getInitials,
  getRoleBadges,
  getRoleChipSx,
} from "@features/settings/utils/settings";
import { getUserStatusColor } from "@features/project-details/utils/projectDetails";
import type { CreateProjectContactRequest } from "@features/settings/types/users";
import type { ProjectContact } from "@features/settings/types/users";
import type { SettingsUserManagementProps } from "@features/settings/types/settings";
import { joinStaffName } from "@utils/staffNameMarker";
import { isInternalAppSupportProject } from "@utils/permission";

/**
 * User management section: stat cards, search, table, role permissions.
 *
 * @param {SettingsUserManagementProps} props - Component props.
 * @returns {JSX.Element} The component.
 */
export default function SettingsUserManagement({
  projectId,
  canAddOrRemoveUsers = true,
  projectTypeLabel,
}: SettingsUserManagementProps): JSX.Element {
  const theme = useTheme();
  // Internal App Support users are added at once, not invited.
  const isInternalApp = isInternalAppSupportProject(projectTypeLabel);
  const [searchQuery, setSearchQuery] = useState("");
  const [page, setPage] = useState(1);
  const [rowsPerPage, setRowsPerPage] = useState(SETTINGS_USER_PAGE_SIZE);
  const [isAddModalOpen, setIsAddModalOpen] = useState(false);
  const [removeTarget, setRemoveTarget] = useState<ProjectContact | null>(null);
  const [resendTarget, setResendTarget] = useState<ProjectContact | null>(null);
  const [editTarget, setEditTarget] = useState<ProjectContact | null>(null);
  const [selectedIds, setSelectedIds] = useState<ReadonlySet<string>>(() => new Set());
  const [isBulkRolesOpen, setIsBulkRolesOpen] = useState(false);
  const [isBulkRemoveOpen, setIsBulkRemoveOpen] = useState(false);

  const {
    data: contacts = [],
    isLoading,
    error,
  } = useGetProjectContacts(projectId);
  const postContact = usePostProjectContact(projectId);
  const deleteContact = useDeleteProjectContact(projectId);
  const patchContact = usePatchProjectContact(projectId);
  const resendInvitation = useResendProjectContactInvitation(projectId);
  const bulkContacts = usePostBulkProjectContacts(projectId);
  const { showError } = useErrorBanner();
  const { showSuccess } = useSuccessBanner();

  const filteredContacts = useMemo(() => {
    if (!searchQuery.trim()) return contacts;
    const normalizedQuery = searchQuery.toLowerCase();
    return contacts.filter((contact) => {
      const roleLabels = getRoleBadges(contact)
        .map((badge) => badge.label)
        .join(" ")
        .toLowerCase();
      return (
        contact.email?.toLowerCase().includes(normalizedQuery) ||
        contact.firstName?.toLowerCase().includes(normalizedQuery) ||
        contact.lastName?.toLowerCase().includes(normalizedQuery) ||
        `${contact.firstName ?? ""} ${contact.lastName ?? ""}`.trim().toLowerCase().includes(normalizedQuery) ||
        roleLabels.includes(normalizedQuery)
      );
    });
  }, [contacts, searchQuery]);

  // Paged on the client: the whole list is already fetched, and search runs
  // over all of it. The page is clamped here rather than reset in an effect,
  // so a list that shrinks (a removal, a refetch) never leaves an empty page.
  // Pending invitations are not paged: they show above the contacts on every
  // page until they resolve.
  const totalPages = Math.max(1, Math.ceil(filteredContacts.length / rowsPerPage));
  const currentPage = Math.min(page, totalPages);
  const pagedContacts = useMemo(
    () => filteredContacts.slice((currentPage - 1) * rowsPerPage, currentPage * rowsPerPage),
    [filteredContacts, currentPage, rowsPerPage],
  );


  const queryClient = useQueryClient();
  const pendingInvites = usePendingInvites({
    projectId,
    // mutateAsync, not mutate: callbacks passed to mutate fire only for the
    // latest call, and several invitations may be in flight at once.
    send: postContact.mutateAsync,
    // Through the query client rather than this component's refetch, which
    // stops working once the admin navigates away while an invitation is
    // still running. type "all" refetches the list even when no page is
    // showing it.
    refetchContacts: async () => {
      const queryKey = [ApiQueryKeys.PROJECT_CONTACTS, projectId];
      await queryClient.refetchQueries({ queryKey, type: "all" });
      return queryClient.getQueryData<ProjectContact[]>(queryKey);
    },
    onInvited: (email, request) =>
      showSuccess(
        `${request.isCsIntegrationUser ? SETTINGS_USER_SYSTEM_USER_ADD_SUCCESS : isInternalApp ? SETTINGS_USER_ADD_SUCCESS : SETTINGS_USER_INVITE_SUCCESS}: ${email}`,
      ),
    onFailed: (email, message) => showError(`${email}: ${message}`),
  });

  // An invitation already in the list is shown as its real row only.
  const visiblePending = useMemo(
    () =>
      pendingInvites.pending.filter(
        (p) =>
          !contacts.some(
            (c) => c.email?.trim().toLowerCase() === p.email.trim().toLowerCase(),
          ),
      ),
    [pendingInvites.pending, contacts],
  );

  const handleAddUser = useCallback(
    (data: CreateProjectContactRequest) => {
      if (!pendingInvites.invite(data)) {
        showError(SETTINGS_USER_INVITE_ALREADY_RUNNING);
        return;
      }
      setIsAddModalOpen(false);
      showSuccess(
        data.isCsIntegrationUser || isInternalApp
          ? `Adding ${data.contactEmail}. ${SETTINGS_USER_ADDING_NOTICE}`
          : `Inviting ${data.contactEmail}. ${SETTINGS_USER_INVITING_NOTICE}`,
      );
    },
    [pendingInvites, showSuccess, showError, isInternalApp],
  );

  // Rows whose resend is still running. The mutation's own variables and
  // mutate callbacks only follow the latest call, and an admin may resend to
  // several rows at once, so each row is tracked here and awaited on its own.
  const [resending, setResending] = useState<ReadonlySet<string>>(() => new Set());
  const { mutateAsync: resendMutateAsync } = resendInvitation;
  const handleResendInvitation = useCallback(
    async (contact: ProjectContact) => {
      const { email } = contact;
      setResending((prev) => new Set(prev).add(email));
      try {
        await resendMutateAsync({ membershipId: contact.membershipId, email });
        showSuccess(`${SETTINGS_USER_RESEND_SUCCESS} to ${email}`);
      } catch (err) {
        showError(err instanceof Error && err.message ? err.message : SETTINGS_USER_RESEND_ERROR);
      } finally {
        setResending((prev) => {
          const next = new Set(prev);
          next.delete(email);
          return next;
        });
      }
    },
    [resendMutateAsync, showSuccess, showError],
  );

  const handleRemoveUser = useCallback(() => {
    if (!removeTarget?.email) return;

    deleteContact.mutate({ membershipId: removeTarget.membershipId, email: removeTarget.email }, {
      onSuccess: () => {
        showSuccess(SETTINGS_USER_REMOVE_SUCCESS);
        window.location.reload();
      },
      onError: (err) => {
        showError(err?.message ?? SETTINGS_USER_REMOVE_ERROR);
      },
    });
  }, [removeTarget, deleteContact, showSuccess, showError]);

  const handleEditUser = useCallback(
    (next: { isCsAdmin: boolean; isLead: boolean; isPortalUser: boolean; isSecurityContact: boolean }) => {
      if (!editTarget?.email) return;
      patchContact.mutate(
        {
          membershipId: editTarget.membershipId,
          email: editTarget.email,
          isCsAdmin: next.isCsAdmin,
          isLead: next.isLead,
          isPortalUser: next.isPortalUser,
          isSecurityContact: next.isSecurityContact,
        },
        {
          onSuccess: () => {
            showSuccess(SETTINGS_USER_SECURITY_UPDATE_SUCCESS);
            window.location.reload();
          },
          onError: (err) => {
            showError(err?.message ?? SETTINGS_USER_UPDATE_ERROR);
          },
        },
      );
    },
    [editTarget, patchContact, showSuccess, showError],
  );

  // The selection is read through the current list, so a contact that was
  // removed or whose row changed drops out of it on its own.
  const selectedContacts = useMemo(
    () => contacts.filter((c) => c.membershipId && selectedIds.has(c.membershipId)),
    [contacts, selectedIds],
  );
  const selectableOnPage = pagedContacts.filter((c) => !!c.membershipId);
  const selectedOnPage = selectableOnPage.filter((c) => selectedIds.has(c.membershipId as string));
  const atSelectionLimit = selectedContacts.length >= BULK_CONTACTS_MAX;
  const canBulkChangeRoles = selectedContacts.every((c) => !c.isCsIntegrationUser);
  const canBulkResend = selectedContacts.every(
    (c) => c.canResendInvitation && !c.isCsIntegrationUser,
  );

  // A selected contact that has left the list (removed, or the list was
  // refreshed) no longer counts against the limit: both toggles start from the
  // ids the current list still has.
  const toggleSelected = useCallback(
    (membershipId: string) => {
      setSelectedIds((prev) => {
        const live = new Set(contacts.map((c) => c.membershipId).filter(Boolean) as string[]);
        const next = new Set([...prev].filter((id) => live.has(id)));
        if (next.has(membershipId)) next.delete(membershipId);
        else if (next.size < BULK_CONTACTS_MAX) next.add(membershipId);
        return next;
      });
    },
    [contacts],
  );

  const togglePageSelected = useCallback(() => {
    setSelectedIds((prev) => {
      const live = new Set(contacts.map((c) => c.membershipId).filter(Boolean) as string[]);
      const next = new Set([...prev].filter((id) => live.has(id)));
      const ids = selectableOnPage.map((c) => c.membershipId as string);
      // Any selected row on the page clears the page's selection, so the
      // control still works at the limit when the page is only partly selected.
      if (ids.some((id) => next.has(id))) {
        ids.forEach((id) => next.delete(id));
      } else {
        for (const id of ids) {
          if (next.size >= BULK_CONTACTS_MAX) break;
          next.add(id);
        }
      }
      return next;
    });
  }, [contacts, selectableOnPage]);

  // Runs one action over the selected contacts and reports each outcome: the
  // ones that worked leave the selection, the ones that did not stay in it so
  // the admin can look at why and try again.
  const runBulk = useCallback(
    (request: Omit<BulkContactsRequest, "membershipIds">, doneMessage: string) => {
      const emailById = new Map(
        selectedContacts.map((c) => [c.membershipId as string, c.email]),
      );
      bulkContacts.mutate(
        { ...request, membershipIds: selectedContacts.map((c) => c.membershipId as string) },
        {
          onSuccess: (res: BulkContactsResponse) => {
            setIsBulkRolesOpen(false);
            setIsBulkRemoveOpen(false);
            setSelectedIds((prev) => {
              const next = new Set(prev);
              res.results.filter((r) => r.status === "ok").forEach((r) => next.delete(r.membershipId));
              return next;
            });
            if (res.succeeded > 0) {
              showSuccess(`${doneMessage}: ${res.succeeded} ${res.succeeded === 1 ? "user" : "users"}`);
            }
            const problems = res.results.filter((r) => r.status !== "ok");
            if (problems.length > 0) {
              const shown = problems.slice(0, 3).map((r) =>
                r.status === "skipped"
                  ? `${emailById.get(r.membershipId) ?? "A user"}: not attempted, try again`
                  : `${emailById.get(r.membershipId) ?? "A user"}: ${r.message ?? SETTINGS_USER_BULK_ERROR}`,
              );
              const more = problems.length > shown.length ? ` (and ${problems.length - shown.length} more)` : "";
              showError(`${shown.join("; ")}${more}`);
            }
          },
          onError: (err) => {
            showError(err?.message || SETTINGS_USER_BULK_ERROR);
          },
        },
      );
    },
    [selectedContacts, bulkContacts, showSuccess, showError],
  );

  const handleBulkRoles = useCallback(
    (flags: BulkRoleFlags) => runBulk({ action: "update_roles", ...flags }, "Roles updated"),
    [runBulk],
  );

  const isEffectiveLoading = isLoading;

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      {/* Search and Add User */}
      <Box
        sx={{
          display: "flex",
          flexDirection: { xs: "column", sm: "row" },
          gap: 1.5,
        }}
      >
        <TextField
          fullWidth
          size="small"
          placeholder={SETTINGS_USER_SEARCH_PLACEHOLDER}
          value={searchQuery}
          onChange={(e) => {
            setSearchQuery(e.target.value);
            setPage(1);
          }}
          InputProps={{
            startAdornment: (
              <InputAdornment position="start">
                <Search size={18} color={theme.palette.text.secondary} />
              </InputAdornment>
            ),
            endAdornment: searchQuery ? (
              <InputAdornment position="end">
                <IconButton
                  size="small"
                  edge="end"
                  onClick={() => {
                    setSearchQuery("");
                    setPage(1);
                  }}
                >
                  <X size={16} />
                </IconButton>
              </InputAdornment>
            ) : undefined,
          }}
        />
        {canAddOrRemoveUsers && (
          <Button
            variant="contained"
            color="warning"
            startIcon={<Plus size={18} />}
            onClick={() => setIsAddModalOpen(true)}
            sx={{ whiteSpace: "nowrap" }}
          >
            {SETTINGS_USER_ADD_BUTTON_LABEL}
          </Button>
        )}
      </Box>

      {canAddOrRemoveUsers && selectedContacts.length > 0 && (
        <Paper
          variant="outlined"
          role="region"
          aria-label="Bulk actions"
          sx={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 1, px: 2, py: 1 }}
        >
          <Typography variant="body2" sx={{ mr: "auto" }}>
            {selectedContacts.length} selected
          </Typography>
          <Tooltip title={canBulkChangeRoles ? "" : SETTINGS_USER_BULK_ROLES_UNAVAILABLE}>
            <span>
              <Button
                size="small"
                variant="outlined"
                startIcon={<PencilLine size={16} />}
                disabled={!canBulkChangeRoles || bulkContacts.isPending}
                onClick={() => setIsBulkRolesOpen(true)}
              >
                Change roles
              </Button>
            </span>
          </Tooltip>
          <Tooltip title={canBulkResend ? "" : SETTINGS_USER_BULK_RESEND_UNAVAILABLE}>
            <span>
              <Button
                size="small"
                variant="outlined"
                startIcon={<Mail size={16} />}
                disabled={!canBulkResend || bulkContacts.isPending}
                onClick={() => runBulk({ action: "resend_invitation" }, "Invitation resent")}
              >
                Resend invitation
              </Button>
            </span>
          </Tooltip>
          <Button
            size="small"
            variant="outlined"
            color="error"
            startIcon={<Trash2 size={16} />}
            disabled={bulkContacts.isPending}
            onClick={() => setIsBulkRemoveOpen(true)}
          >
            Remove
          </Button>
          <Button
            size="small"
            disabled={bulkContacts.isPending}
            onClick={() => setSelectedIds(new Set())}
          >
            Clear
          </Button>
        </Paper>
      )}

      {/* Users table */}
      <TableContainer component={Paper} variant="outlined">
        <Table>
          <TableHead>
            <TableRow>
              {canAddOrRemoveUsers && (
                <TableCell padding="checkbox">
                  <Checkbox
                    size="small"
                    inputProps={{ "aria-label": "Select all users on this page" }}
                    checked={selectableOnPage.length > 0 && selectedOnPage.length === selectableOnPage.length}
                    indeterminate={selectedOnPage.length > 0 && selectedOnPage.length < selectableOnPage.length}
                    disabled={selectableOnPage.length === 0 || bulkContacts.isPending}
                    onChange={togglePageSelected}
                  />
                </TableCell>
              )}
              <TableCell>{SETTINGS_USER_TABLE_HEADERS.user}</TableCell>
              <TableCell>{SETTINGS_USER_TABLE_HEADERS.role}</TableCell>
              <TableCell>{SETTINGS_USER_TABLE_HEADERS.status}</TableCell>
              {canAddOrRemoveUsers && (
                <TableCell align="right">
                  {SETTINGS_USER_TABLE_HEADERS.actions}
                </TableCell>
              )}
            </TableRow>
          </TableHead>
          <TableBody>
            {isEffectiveLoading ? (
              Array.from({ length: 3 }).map((_, i) => (
                <TableRow key={i}>
                  {canAddOrRemoveUsers && <TableCell padding="checkbox" />}
                  <TableCell>
                    <Box
                      sx={{ display: "flex", alignItems: "center", gap: 1.5 }}
                    >
                      <Skeleton variant="circular" width={40} height={40} />
                      <Box>
                        <Skeleton variant="text" width={100} height={20} />
                        <Skeleton variant="text" width={140} height={16} />
                      </Box>
                    </Box>
                  </TableCell>
                  <TableCell>
                    <Skeleton variant="rounded" width={70} height={24} />
                  </TableCell>
                  <TableCell>
                    <Skeleton variant="rounded" width={60} height={24} />
                  </TableCell>
                  {canAddOrRemoveUsers && (
                    <TableCell>
                      <Box
                        sx={{
                          display: "flex",
                          gap: 0.5,
                          justifyContent: "flex-end",
                        }}
                      >
                        <Skeleton variant="circular" width={32} height={32} />
                      </Box>
                    </TableCell>
                  )}
                </TableRow>
              ))
            ) : error ? (
              <TableRow>
                <TableCell
                  colSpan={canAddOrRemoveUsers ? 5 : 3}
                  align="center"
                  sx={{ py: 3 }}
                >
                  <ErrorIndicator entityName="users" size="medium" />
                </TableCell>
              </TableRow>
            ) : filteredContacts.length === 0 && visiblePending.length === 0 ? (
              <TableRow>
                <TableCell
                  colSpan={canAddOrRemoveUsers ? 5 : 3}
                  align="center"
                  sx={{ py: 3 }}
                >
                  <Typography variant="body2" color="text.secondary">
                    {SETTINGS_USER_EMPTY_MESSAGE}
                  </Typography>
                </TableCell>
              </TableRow>
            ) : (
              [
                ...visiblePending.map((invite) => (
                  <PendingInviteRow
                    key={`pending-${invite.email}`}
                    invite={invite}
                    showActions={canAddOrRemoveUsers}
                    onRetry={pendingInvites.retry}
                    onDismiss={pendingInvites.dismiss}
                  />
                )),
                ...pagedContacts.map((contact, index) => (
                <TableRow
                  key={`${contact.id}-${index}`}
                  hover
                  selected={!!contact.membershipId && selectedIds.has(contact.membershipId)}
                >
                  {canAddOrRemoveUsers && (
                    <TableCell padding="checkbox">
                      {contact.membershipId ? (
                        <Tooltip
                          title={
                            atSelectionLimit && !selectedIds.has(contact.membershipId)
                              ? SETTINGS_USER_BULK_MAX_TOOLTIP
                              : ""
                          }
                        >
                          <span>
                            <Checkbox
                              size="small"
                              inputProps={{ "aria-label": `Select ${contact.email ?? "user"}` }}
                              checked={selectedIds.has(contact.membershipId)}
                              disabled={
                                bulkContacts.isPending ||
                                (atSelectionLimit && !selectedIds.has(contact.membershipId))
                              }
                              onChange={() => toggleSelected(contact.membershipId as string)}
                            />
                          </span>
                        </Tooltip>
                      ) : null}
                    </TableCell>
                  )}
                  <TableCell>
                    <Box
                      sx={{ display: "flex", alignItems: "center", gap: 1.5 }}
                    >
                      <Box
                        sx={{
                          width: 40,
                          height: 40,
                          borderRadius: "50%",
                          bgcolor: getAvatarColor(
                            contact.id ?? contact.email ?? "",
                          ),
                          color: "white",
                          display: "flex",
                          alignItems: "center",
                          justifyContent: "center",
                          typography: "body2",
                          fontWeight: 600,
                        }}
                      >
                        {getInitials(
                          contact.firstName ?? undefined,
                          contact.lastName,
                          contact.email,
                        )}
                      </Box>
                      <Box>
                        <Typography variant="body2">
                          {joinStaffName(contact.firstName, contact.lastName) ||
                            NULL_PLACEHOLDER}
                        </Typography>
                        <Typography variant="caption" color="text.secondary">
                          {contact.email ?? NULL_PLACEHOLDER}
                        </Typography>
                      </Box>
                    </Box>
                  </TableCell>
                  <TableCell>
                    <RoleBadgeList contact={contact} />
                  </TableCell>
                  <TableCell>
                    <Chip
                      size="small"
                      label={contact.isCsIntegrationUser ? "REGISTERED" : (contact.membershipStatus ?? NULL_PLACEHOLDER)}
                      variant="outlined"
                      color={getUserStatusColor(contact.isCsIntegrationUser ? "REGISTERED" : (contact.membershipStatus ?? ""))}
                      sx={{ typography: "caption" }}
                    />
                  </TableCell>
                  {canAddOrRemoveUsers && (
                    <TableCell align="right">
                      <Box
                        sx={{
                          display: "flex",
                          gap: 0.5,
                          justifyContent: "flex-end",
                        }}
                      >
                        {contact.canResendInvitation && !contact.isCsIntegrationUser && (
                          <Tooltip title={SETTINGS_USER_RESEND_TOOLTIP}>
                            <span>
                              <IconButton
                                size="small"
                                aria-label="Resend invitation"
                                disabled={resending.has(contact.email)}
                                onClick={() => setResendTarget(contact)}
                              >
                                <Mail size={16} />
                              </IconButton>
                            </span>
                          </Tooltip>
                        )}
                        {!contact.isCsIntegrationUser && (
                          <Tooltip title={SETTINGS_USER_EDIT_TOOLTIP}>
                            <span>
                              <IconButton
                                size="small"
                                aria-label="Edit user"
                                onClick={() => setEditTarget(contact)}
                              >
                                <PencilLine size={16} />
                              </IconButton>
                            </span>
                          </Tooltip>
                        )}
                        <Tooltip title={SETTINGS_USER_REMOVE_TOOLTIP}>
                          <span>
                            <IconButton
                              size="small"
                              color="error"
                              aria-label="Remove user"
                              onClick={() => setRemoveTarget(contact)}
                            >
                              <Trash2 size={16} />
                            </IconButton>
                          </span>
                        </Tooltip>
                      </Box>
                    </TableCell>
                  )}
                </TableRow>
                )),
              ]
            )}
          </TableBody>
        </Table>
      </TableContainer>

      <ListPagination
        totalRecords={filteredContacts.length}
        page={currentPage}
        rowsPerPage={rowsPerPage}
        onPageChange={(_, value) => setPage(value)}
        onRowsPerPageChange={(newSize) => {
          setRowsPerPage(newSize);
          setPage(1);
        }}
      />

      {/* Role Permissions */}
      <Paper
        sx={{
          p: 2.5,
          bgcolor: alpha(theme.palette.info.main, 0.06),
          border: "1px solid",
          borderColor: alpha(theme.palette.info.main, 0.2),
        }}
      >
        <Typography
          variant="h6"
          sx={{ mb: 4, display: "flex", alignItems: "center", gap: 1 }}
        >
          <Shield size={20} color={theme.palette.text.primary} />
          {SETTINGS_USER_ROLE_PERMISSIONS_TITLE}
        </Typography>
        <Grid container spacing={2}>
          {ROLE_CONFIG.map((role) => {
            const RoleIcon = role.Icon;
            const roleColor =
              role.paletteKey === "secondary"
                ? (colors.purple?.[600] ?? theme.palette.primary.main)
                : (theme.palette[role.paletteKey]?.main ??
                  theme.palette.text.primary);
            return (
              <Grid key={role.id} size={{ xs: 12, sm: 6, md: 3 }}>
                <Box>
                  <Box
                    sx={{
                      display: "flex",
                      alignItems: "center",
                      gap: 1,
                      mb: 2,
                    }}
                  >
                    <RoleIcon size={18} color={roleColor} />
                    <Typography variant="subtitle2">{role.label}</Typography>
                  </Box>
                  <Box
                    component="ul"
                    sx={{
                      m: 0,
                      pl: 2.5,
                      listStyle: "disc",
                      "& li": { mb: 0.5 },
                    }}
                  >
                    {role.permissions.map((p) => (
                      <li key={p}>
                        <Typography
                          variant="caption"
                          color="text.secondary"
                          component="span"
                        >
                          {p}
                        </Typography>
                      </li>
                    ))}
                  </Box>
                </Box>
              </Grid>
            );
          })}
        </Grid>
      </Paper>

      <AddUserModal
        open={isAddModalOpen}
        projectId={projectId}
        projectTypeLabel={projectTypeLabel}
        onClose={() => setIsAddModalOpen(false)}
        onSubmit={handleAddUser}
      />

      <EditUserModal
        open={editTarget !== null}
        contact={editTarget}
        projectTypeLabel={projectTypeLabel}
        isSubmitting={patchContact.isPending}
        onClose={() => setEditTarget(null)}
        onSubmit={handleEditUser}
      />

      <ResendInvitationModal
        open={resendTarget !== null}
        contact={resendTarget}
        isResending={resendTarget !== null && resending.has(resendTarget.email)}
        onClose={() => setResendTarget(null)}
        onConfirm={() => {
          if (!resendTarget) return;
          void handleResendInvitation(resendTarget).then(() => setResendTarget(null));
        }}
      />

      <BulkRolesModal
        open={isBulkRolesOpen}
        count={selectedContacts.length}
        isInternalApp={isInternalApp}
        isSubmitting={bulkContacts.isPending}
        onClose={() => setIsBulkRolesOpen(false)}
        onSubmit={handleBulkRoles}
      />

      <BulkRemoveModal
        open={isBulkRemoveOpen}
        count={selectedContacts.length}
        isRemoving={bulkContacts.isPending}
        onClose={() => setIsBulkRemoveOpen(false)}
        onConfirm={() => runBulk({ action: "deactivate" }, "Users removed")}
      />

      <RemoveUserModal
        open={removeTarget !== null}
        contact={removeTarget}
        isDeleting={deleteContact.isPending}
        onClose={() => setRemoveTarget(null)}
        onConfirm={handleRemoveUser}
      />
    </Box>
  );
}

interface PendingInviteRowProps {
  invite: PendingInvite;
  showActions: boolean;
  onRetry: (email: string) => void;
  onDismiss: (email: string) => void;
}

/** Role chips for a contact, or a muted note when the contact holds no project role. */
function RoleBadgeList({ contact }: { contact: ProjectContact }): JSX.Element {
  const badges = getRoleBadges(contact);
  if (badges.length === 0) {
    return (
      <Typography variant="body2" color="text.secondary">
        {SETTINGS_USER_NO_ROLE_LABEL}
      </Typography>
    );
  }
  return (
    <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
      {badges.map((badge) => (
        <Chip
          key={badge.label}
          size="small"
          icon={<badge.Icon size={12} />}
          label={badge.label}
          variant="outlined"
          color={badge.chipColor}
          sx={getRoleChipSx(badge.chipColor)}
        />
      ))}
    </Box>
  );
}

/**
 * A table row for an invitation that is not yet a contact: shown straight
 * away with the details the admin entered, so the page never waits on the
 * several seconds an invitation takes.
 *
 * @param {PendingInviteRowProps} props - The invitation and its actions.
 * @returns {JSX.Element} The row.
 */
function PendingInviteRow({
  invite,
  showActions,
  onRetry,
  onDismiss,
}: PendingInviteRowProps): JSX.Element {
  const { request, status, error, email } = invite;
  const name = joinStaffName(request.contactFirstName, request.contactLastName);
  const roleSource = {
    email,
    firstName: request.contactFirstName,
    lastName: request.contactLastName,
    isCsAdmin: !!request.isCsAdmin,
    isLead: !!request.isLead,
    isPortalUser: !!request.isPortalUser,
    isSecurityContact: !!request.isSecurityContact,
    isCsIntegrationUser: !!request.isCsIntegrationUser,
  } as ProjectContact;

  const retryLabel = request.isCsIntegrationUser
    ? SETTINGS_USER_SYSTEM_USER_RETRY_TOOLTIP
    : SETTINGS_USER_RETRY_TOOLTIP;
  const dismissLabel = request.isCsIntegrationUser ? "Dismiss" : "Dismiss invitation";

  const statusChip =
    status === "inviting" ? (
      <Chip
        size="small"
        variant="outlined"
        icon={<CircularProgress size={12} color="inherit" aria-hidden />}
        label={
          request.isCsIntegrationUser
            ? SETTINGS_USER_PENDING_STATUS.adding
            : SETTINGS_USER_PENDING_STATUS.inviting
        }
        sx={{ typography: "caption" }}
      />
    ) : status === "failed" ? (
      <Tooltip title={error ?? ""}>
        <Chip
          size="small"
          variant="outlined"
          color="error"
          label={SETTINGS_USER_PENDING_STATUS.failed}
          sx={{ typography: "caption" }}
        />
      </Tooltip>
    ) : (
      <Tooltip
        title={
          request.isCsIntegrationUser
            ? SETTINGS_USER_SYSTEM_USER_PENDING_PROCESSING_TOOLTIP
            : SETTINGS_USER_PENDING_PROCESSING_TOOLTIP
        }
      >
        <Chip
          size="small"
          variant="outlined"
          color="warning"
          label={SETTINGS_USER_PENDING_STATUS.processing}
          sx={{ typography: "caption" }}
        />
      </Tooltip>
    );

  return (
    <TableRow data-testid={`pending-invite-${email}`} aria-busy={status === "inviting"}>
      {showActions && <TableCell padding="checkbox" />}
      <TableCell>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
          <Box
            sx={{
              width: 40,
              height: 40,
              borderRadius: "50%",
              bgcolor: getAvatarColor(email),
              color: "white",
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              typography: "body2",
              fontWeight: 600,
              opacity: status === "inviting" ? 0.6 : 1,
            }}
          >
            {getInitials(request.contactFirstName, request.contactLastName, email)}
          </Box>
          <Box>
            <Typography variant="body2">{name || NULL_PLACEHOLDER}</Typography>
            <Typography variant="caption" color="text.secondary">
              {email}
            </Typography>
            {status === "failed" && error && (
              <Typography variant="caption" color="error" sx={{ display: "block" }}>
                {error}
              </Typography>
            )}
          </Box>
        </Box>
      </TableCell>
      <TableCell>
        <RoleBadgeList contact={roleSource} />
      </TableCell>
      <TableCell>
        {/* Processing can arrive with no toast, so announce the change. */}
        <Box component="span" role="status" aria-live="polite">
          {statusChip}
        </Box>
      </TableCell>
      {showActions && (
        <TableCell align="right">
          <Box sx={{ display: "flex", gap: 0.5, justifyContent: "flex-end" }}>
            {status !== "inviting" && (
              <Tooltip title={retryLabel}>
                <IconButton size="small" aria-label={retryLabel} onClick={() => onRetry(email)}>
                  <RefreshCw size={16} />
                </IconButton>
              </Tooltip>
            )}
            {status !== "inviting" && (
              <Tooltip title={SETTINGS_USER_DISMISS_TOOLTIP}>
                <IconButton size="small" aria-label={dismissLabel} onClick={() => onDismiss(email)}>
                  <X size={16} />
                </IconButton>
              </Tooltip>
            )}
          </Box>
        </TableCell>
      )}
    </TableRow>
  );
}
