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

import { Box, Typography } from "@wso2/oxygen-ui";
import { useParams } from "react-router";
import { useState, useMemo, useEffect, type JSX } from "react";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import useGetProjectDetails from "@api/useGetProjectDetails";
import useGetProjectContacts from "@features/settings/api/useGetProjectContacts";
import useCustomerPermissions, { normalizeCustomerRoles } from "@hooks/useCustomerPermissions";
import { isPendingVerificationSettingsEnabled } from "@config/pendingVerificationSettingsConfig";
import TabBar from "@components/tab-bar/TabBar";
import SettingsAiAssistant from "@features/settings/components/SettingsAiAssistant";
import SettingsVerification from "@features/settings/components/SettingsVerification";
import SettingsDisplay from "@features/settings/components/SettingsDisplay";
import SettingsUserManagement from "@features/settings/components/SettingsUserManagement";
import SettingsRegistryTokens from "@features/settings/components/SettingsRegistryTokens";
import {
  SETTINGS_PAGE_TABS,
  SETTINGS_PROJECT_NOT_FOUND_MESSAGE,
} from "@features/settings/constants/settingsConstants";
import { SettingsPageTabId } from "@features/settings/types/settings";
import { resolveSettingsPageTabId } from "@features/settings/utils/settingsPage";
import { consumePendingSettingsTab } from "@features/settings/utils/settingsStorage";
import { ProjectType } from "@/types/permission";
import { isInternalAppSupportProject, isProjectRestricted } from "@utils/permission";
import { hasCustomerAdminRole } from "@features/settings/utils/settings";

/**
 * Settings page with User Management and AI Assistant tabs.
 *
 * @returns {JSX.Element} The Settings page.
 */
export default function SettingsPage(): JSX.Element {
  const { projectId } = useParams<{ projectId: string }>();
  const [activeTab, setActiveTab] = useState<string>(SettingsPageTabId.USERS);
  const { data: userDetails } = useGetUserDetails();

  useEffect(() => {
    const pending = consumePendingSettingsTab();
    if (pending) setActiveTab(pending);
  }, []);
  const { data: projectDetails } = useGetProjectDetails(projectId || "");

  const isCustomerAdmin = useMemo(
    () => hasCustomerAdminRole(userDetails?.roles),
    [userDetails?.roles],
  );
  // An Internal App Support project has no account-wide admin role: whoever
  // holds the project's own Admin group there manages its users, and only there.
  const isInternalApp = isInternalAppSupportProject(projectDetails?.type?.label);
  const { data: projectContacts } = useGetProjectContacts(projectId || "");
  // The caller's own Admin membership on THIS project (any project type). It is
  // what lets WSO2 staff -- who hold no account-wide admin role -- manage the
  // users of a project they are an Admin contact of, as a customer would.
  const isProjectAdminContact = useMemo(() => {
    const me = userDetails?.email?.trim().toLowerCase();
    return (
      !!me &&
      (projectContacts ?? []).some(
        (c) => c.isCsAdmin && c.email?.trim().toLowerCase() === me,
      )
    );
  }, [projectContacts, userDetails?.email]);
  const isInternalProjectAdmin = isInternalApp && isProjectAdminContact;
  const isStaff = useMemo(() => {
    const roles = normalizeCustomerRoles(userDetails?.roles);
    return roles.includes("internal") || roles.includes("agent");
  }, [userDetails?.roles]);
  // Partner admins manage contacts too; the backend already allows them. On an
  // Internal App Support project the account-wide admin roles do not count:
  // only the project's own Admin manages its users. A staff user (account
  // manager, CSM, technical owner...) who is an Admin contact of the project is
  // treated as that project's admin; without a contact they stay read only.
  const canManageUsers = useMemo(
    () =>
      isInternalApp
        ? isInternalProjectAdmin
        : isCustomerAdmin ||
          normalizeCustomerRoles(userDetails?.roles).includes("partner_admin") ||
          (isStaff && isProjectAdminContact),
    [isInternalApp, isCustomerAdmin, isInternalProjectAdmin, isStaff, isProjectAdminContact, userDetails?.roles],
  );

  // The AI Assistant settings save through PATCH /projects/{id}, which the
  // backend gates on projects:update. Deriving the UI from the same permission
  // keeps the two from disagreeing. Only customer_admin holds it; WSO2-side
  // roles are intentionally excluded (mirrors rbac.go in backend-v2).
  const { can } = useCustomerPermissions();
  // On an Internal App Support project that permission alone is not enough:
  // the AI settings, like user management, belong to the project's own Admin.
  const canUpdateProject =
    can("projects", "update") && (!isInternalApp || isInternalProjectAdmin);

  const isRestricted = isProjectRestricted(projectDetails?.closureState);

  const hideRestrictedTabs = useMemo(() => {
    const projectTypeLabel = projectDetails?.type?.label;
    return (
      projectTypeLabel === ProjectType.CLOUD_SUPPORT ||
      projectTypeLabel === ProjectType.CLOUD_EVALUATION_SUPPORT
    );
  }, [projectDetails?.type?.label]);

  // Kill switch for the Pending Verification tab, hidden until the
  // auto-closure scheduler integration is deployed -- see
  // isPendingVerificationSettingsEnabled's own doc comment.
  const isVerificationSettingsEnabled = useMemo(
    () => isPendingVerificationSettingsEnabled(),
    [],
  );

  const tabs = useMemo(() => {
    let result: Array<(typeof SETTINGS_PAGE_TABS)[number]> = [
      ...SETTINGS_PAGE_TABS,
    ];
    if (hideRestrictedTabs) {
      result = result.filter((tab) => tab.id !== SettingsPageTabId.REGISTRY_TOKENS);
    }
    if (!isVerificationSettingsEnabled) {
      result = result.filter((tab) => tab.id !== SettingsPageTabId.VERIFICATION);
    }
    return result;
  }, [hideRestrictedTabs, isVerificationSettingsEnabled]);

  const safeActiveTab = useMemo(() => {
    const resolved = resolveSettingsPageTabId(activeTab);
    if (hideRestrictedTabs && resolved === SettingsPageTabId.REGISTRY_TOKENS) {
      return SettingsPageTabId.AI;
    }
    if (!isVerificationSettingsEnabled && resolved === SettingsPageTabId.VERIFICATION) {
      return SettingsPageTabId.USERS;
    }
    return activeTab;
  }, [activeTab, hideRestrictedTabs, isVerificationSettingsEnabled]);

  const displayTab = useMemo(
    () => resolveSettingsPageTabId(safeActiveTab),
    [safeActiveTab],
  );

  if (!projectId) {
    return (
      <Box sx={{ p: 3 }}>
        <Typography variant="body1" color="text.secondary">
          {SETTINGS_PROJECT_NOT_FOUND_MESSAGE}
        </Typography>
      </Box>
    );
  }

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 3 }}>
      <TabBar
        tabs={tabs.map((t) => ({
          id: t.id,
          label: t.label,
          icon: t.icon,
        }))}
        activeTab={displayTab}
        onTabChange={setActiveTab}
        sx={{ mb: 0 }}
      />

      {displayTab === SettingsPageTabId.USERS && (
        <SettingsUserManagement
          projectId={projectId}
          canAddOrRemoveUsers={canManageUsers && !isRestricted}
          projectTypeLabel={projectDetails?.type?.label}
        />
      )}
      {displayTab === SettingsPageTabId.AI && (
        <SettingsAiAssistant projectId={projectId} canEdit={canUpdateProject} />
      )}
      {displayTab === SettingsPageTabId.VERIFICATION && (
        <SettingsVerification projectId={projectId} canEdit={canUpdateProject} />
      )}
      {displayTab === SettingsPageTabId.REGISTRY_TOKENS && (
        <SettingsRegistryTokens
          projectId={projectId}
          isAdmin={isInternalApp ? isInternalProjectAdmin : isCustomerAdmin}
          isRestricted={isRestricted}
        />
      )}
      {displayTab === SettingsPageTabId.DISPLAY && <SettingsDisplay />}
    </Box>
  );
}
