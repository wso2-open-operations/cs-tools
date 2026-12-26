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

import { type JSX } from "react";
import {
  Navigate,
  Outlet,
  Route,
  Routes,
  useLocation,
  useParams,
  useSearchParams,
} from "react-router";
import AuthGuard from "@layouts/AuthGuard";
import { plgRoutes } from "@features/plg/PlgRoutes";
import { wso2CloudRoutes } from "@features/csm-wso2-cloud/Wso2CloudRoutes";
import {
  LegacyQueryTabRedirect,
  SectionIndexRedirect,
} from "@components/section-tabs/SectionTabs";
import { navNodeForPath } from "@config/csmNavItems";
import {
  featureStateForPath,
  firstEnabledDestination,
} from "@config/featureFlags";
import { useFeaturePreviewOverrides } from "@config/featurePreview";
import { usePortalAccess, useSafeCurrentUserId } from "@context/current-user/usePortalAccess";
import {
  POST_LOGIN_REDIRECT_KEY,
  PostLoginRedirectConsumer,
} from "@layouts/postLoginRedirect";
import ErrorLayout from "@layouts/ErrorLayout";
import CsmComingSoonPage from "@features/csm-coming-soon/pages/CsmComingSoonPage";
import Error401Page from "@components/error/Error401Page";
import Error403Page from "@components/error/Error403Page";
import Error404Page from "@components/error/Error404Page";
import RequireWriteAccess from "@components/RequireWriteAccess";
import { ErrorBannerProvider } from "@context/error-banner/ErrorBannerContext";
import { SuccessBannerProvider } from "@context/success-banner/SuccessBannerContext";
import { LoaderProvider } from "@context/linear-loader/LoaderContext";
import { ErrorPageProvider } from "@context/error-page/ErrorPageContext";
import CaseDetailRouteSync from "@features/case-tabs/components/CaseDetailRouteSync";
import { useAppMountedSignal } from "@utils/appMountedEvent";

/*
 * Authenticated feature pages used to be lazily loaded (one chunk per route),
 * fetched only when their route was visited. That meant navigating to a
 * not-yet-visited route triggered a fresh network fetch + module evaluation
 * mid-session, which could stall the UI for a beat — especially for a larger
 * page chunk or a slow/variable connection. They are now imported eagerly so
 * every page ships in the initial load and no route navigation ever triggers
 * a runtime chunk fetch. Error pages and the shared CsmComingSoonPage were
 * already eager (tiny, immediate fallbacks) and are unaffected.
 */
import CsmDashboardPage from "@features/csm-dashboard/pages/CsmDashboardPage";
import CsmDashboardsLayout from "@features/csm-dashboard/pages/CsmDashboardsLayout";
import ProductDiscussionDashboardPage from "@features/csm-dashboard/pages/ProductDiscussionDashboardPage";
import MyDashboardsPage from "@features/csm-custom-dashboards/pages/MyDashboardsPage";
import SharedDashboardsPage from "@features/csm-custom-dashboards/pages/SharedDashboardsPage";
import OpenDashboardLinkPage from "@features/csm-custom-dashboards/pages/OpenDashboardLinkPage";
import GenerateDashboardPage from "@features/csm-custom-dashboards/pages/GenerateDashboardPage";
import EditCustomDashboardPage from "@features/csm-custom-dashboards/pages/EditCustomDashboardPage";
import CsMonitorDashboardPage from "@features/csm-dashboard/pages/CsMonitorDashboardPage";
import DashboardWidgetPreviewPage from "@features/csm-dashboard/pages/DashboardWidgetPreviewPage";
import CsmCasesPage from "@features/csm-cases/pages/CsmCasesPage";
import CsmCaseCreatePage from "@features/csm-cases/pages/CsmCaseCreatePage";
import OperationsPage from "@features/csm-operations/pages/OperationsPage";
import StopCallAlertsPage from "@features/csm-operations/pages/StopCallAlertsPage";
import CreateServiceRequestPage from "@features/csm-operations/pages/CreateServiceRequestPage";
import CreateChangeRequestPage from "@features/csm-operations/pages/CreateChangeRequestPage";
import CreateIncidentPage from "@features/csm-operations/pages/CreateIncidentPage";
import ProblemDetailPage from "@features/csm-operations/pages/ProblemDetailPage";
import IncidentTaskDetailPage from "@features/csm-operations/pages/IncidentTaskDetailPage";
import CreateProblemPage from "@features/csm-operations/pages/CreateProblemPage";
import OutageDetailPage from "@features/csm-operations/pages/OutageDetailPage";
import AlertMuteRuleFormPage from "@features/csm-operations/pages/AlertMuteRuleFormPage";
import AlertMuteRuleDetailPage from "@features/csm-operations/pages/AlertMuteRuleDetailPage";
import SreAlertDetailPage from "@features/csm-operations/pages/SreAlertDetailPage";
import CreateOutagePage from "@features/csm-operations/pages/CreateOutagePage";
import StandardChangeTemplateDetailPage from "@features/csm-operations/pages/StandardChangeTemplateDetailPage";
import StandardChangeProposalPage from "@features/csm-operations/pages/StandardChangeProposalPage";
import {
  OperationsIndexRedirect,
  StandardChangesPathRedirect,
} from "@features/csm-operations/pages/OperationsLegacyRedirects";
import CsmAdminLayout from "@features/csm-admin/pages/CsmAdminLayout";
import CsmUserManagementLandingPage from "@features/csm-admin/pages/CsmUserManagementLandingPage";
import CsmUsersPage from "@features/csm-users/pages/CsmUsersPage";
import UserProfilePage from "@features/csm-users/pages/UserProfilePage";
import CsmRolesPage from "@features/csm-admin/pages/CsmRolesPage";
import RoleMembersPage from "@features/csm-admin/pages/RoleMembersPage";
import CsmGroupsPage from "@features/csm-admin/pages/CsmGroupsPage";
import GroupMembersPage from "@features/csm-admin/pages/GroupMembersPage";
import CsmTeamsPage from "@features/csm-admin/pages/CsmTeamsPage";
import CsmEscalationAccessPage from "@features/csm-admin/pages/CsmEscalationAccessPage";
import TeamMembersPage from "@features/csm-admin/pages/TeamMembersPage";
import DashboardBuilderRouteGuard from "@features/csm-admin/dashboards/pages/DashboardBuilderRouteGuard";
import CsmDashboardBuilderListPage from "@features/csm-admin/dashboards/pages/CsmDashboardBuilderListPage";
import CsmDashboardBuilderEditorPage from "@features/csm-admin/dashboards/pages/CsmDashboardBuilderEditorPage";
import CsmDashboardSharedConfigPage from "@features/csm-admin/dashboards/pages/CsmDashboardSharedConfigPage";
import CsmBannersRouteGuard from "@features/csm-admin/banners/CsmBannersRouteGuard";
import CsmBannersPage from "@features/csm-admin/banners/CsmBannersPage";
import CsmSlaEngineRouteGuard from "@features/csm-admin/sla-engine/CsmSlaEngineRouteGuard";
import ProductCatalogRouteGuard from "@features/csm-products/components/ProductCatalogRouteGuard";
import CsmSlaEnginePage from "@features/csm-admin/sla-engine/CsmSlaEnginePage";
import CsmAuditLogRouteGuard from "@features/csm-admin/audit-log/CsmAuditLogRouteGuard";
import CsmAuditLogPage from "@features/csm-admin/audit-log/CsmAuditLogPage";
import CsmInternalAccountsRouteGuard from "@features/csm-admin/internal-accounts/CsmInternalAccountsRouteGuard";
import CsmInternalAccountsPage from "@features/csm-admin/internal-accounts/CsmInternalAccountsPage";
import CsmInternalAccountDetailPage from "@features/csm-admin/internal-accounts/CsmInternalAccountDetailPage";
import CsmInternalProjectDetailPage from "@features/csm-admin/internal-accounts/CsmInternalProjectDetailPage";
import CsmCustomersLayout from "@features/csm-customers/pages/CsmCustomersLayout";
import CsmAccountsPage from "@features/csm-accounts/pages/CsmAccountsPage";
import CsmAccountDetailPage from "@features/csm-accounts/pages/CsmAccountDetailPage";
import CsmProjectsPage from "@features/csm-projects/pages/CsmProjectsPage";
import CsmTeamSchedulePage from "@features/csm-team-schedule/pages/CsmTeamSchedulePage";
import CsmSkillsPage from "@features/csm-skills/pages/CsmSkillsPage";
import CsmProjectDetailPage from "@features/csm-projects/pages/CsmProjectDetailPage";
import ConversationDetailPage from "@features/csm-projects/pages/ConversationDetailPage";
import CsmUpdatesPage from "@features/updates/pages/CsmUpdatesPage";
import CsmSecurityCenterPage from "@features/csm-security-center/pages/CsmSecurityCenterPage";
import CreateSecurityReportPage from "@features/csm-security-center/pages/CreateSecurityReportPage";
import ProductVulnerabilityDetailPage from "@features/csm-security-center/pages/ProductVulnerabilityDetailPage";
import CsmEngagementsPage from "@features/csm-engagements/pages/CsmEngagementsPage";
import CsmEngagementCreatePage from "@features/csm-engagements/pages/CsmEngagementCreatePage";
import CsmAllocationsPage from "@features/csm-allocations/pages/CsmAllocationsPage";
import CsmAllocationDetailPage from "@features/csm-allocations/pages/CsmAllocationDetailPage";
import CsmTimeCardsPage from "@features/csm-timecards/pages/CsmTimeCardsPage";
import CsmAnnouncementsPage from "@features/csm-announcements/pages/CsmAnnouncementsPage";
import CsmAnnouncementCreatePage from "@features/csm-announcements/pages/CsmAnnouncementCreatePage";
import CsmApprovalsPage from "@features/csm-approvals/pages/CsmApprovalsPage";
import CsmApprovalDetailPage from "@features/csm-approvals/pages/CsmApprovalDetailPage";
import HelpPage from "@features/help/pages/HelpPage";
import CsmToolsPage from "@features/csm-tools/pages/CsmToolsPage";
import CsmKBArticlesLayout from "@features/csm-kb-articles/pages/CsmKBArticlesLayout";
import ProductsLayout from "@features/csm-products/pages/ProductsLayout";
import ProductCatalogPage from "@features/csm-products/pages/ProductCatalogPage";
import CatalogProductNamesPage from "@features/csm-products/pages/CatalogProductNamesPage";
import ReleaseLinesPage from "@features/csm-products/pages/ReleaseLinesPage";
import CsmKBArticlesAllPage from "@features/csm-kb-articles/pages/CsmKBArticlesAllPage";
import CsmKBArticlesListPage from "@features/csm-kb-articles/pages/CsmKBArticlesListPage";
import CsmKBArticleEditorPage from "@features/csm-kb-articles/pages/CsmKBArticleEditorPage";
import CsmKBArticleHistoryDetailPage from "@features/csm-kb-articles/pages/CsmKBArticleHistoryDetailPage";
import CsmKBReviewQueuePage from "@features/csm-kb-articles/pages/CsmKBReviewQueuePage";
import CsmKBAdminPage from "@features/csm-kb-articles/pages/CsmKBAdminPage";
// The pages below (Time project report, Usage Metrics, Customer Health) have
// no modern/entity-service-backed equivalent.
// Relocated out of the former "sales-sa"/"Support Portal Lite" tree (now
// deleted); routing/audience-gating for each is isSplAudience, except Usage
// Metrics (canViewUsageMetrics) and Customer Health (canViewCustomerHealth) —
// see each flag's own doc comment.
import SlaReportPage from "@features/csm-reports/pages/SlaReportPage";
import TimelogsReportPage from "@features/csm-reports/pages/TimelogsReportPage";
import UsageMetricsTabsPage from "@features/csm-usage-metrics/pages/UsageMetricsTabsPage";
import CustomerHealthDashboardPage from "@features/csm-customer-health/pages/CustomerHealthDashboardPage";
import CustomerHealthDetailPage from "@features/csm-customer-health/pages/CustomerHealthDetailPage";
import CsReportPage from "@features/csm-reports/pages/CsReportPage";

/**
 * Landing for `/`. Defers to AuthGuard's post-login deep-link restore when a
 * redirect is pending (rendering nothing so it doesn't race the restore).
 *
 * Also defers — rendering nothing rather than navigating to `/dashboard` —
 * while a `?goto=`/`?q=` deep link is still being resolved by `QuickNav`
 * (mounted in the persistent header, above this route's `Outlet`). Without
 * this, `/?goto=CS0441150` would navigate straight to `/dashboard` and start
 * fetching every dashboard widget in the background, purely to sit behind
 * the search palette while it resolves — wasted work for a link whose whole
 * point is to jump straight to one record. `QuickNav` clears `goto`/`q` from
 * the URL itself once it actually navigates away (the single-match case) or
 * once the user closes the palette without picking anything (see its
 * `close()`); either way, this component naturally proceeds to the normal
 * `/dashboard` redirect on its next render once the params are gone.
 *
 * A pure read of sessionStorage/search params — AuthGuard and QuickNav own
 * clearing their respective keys.
 */
function RootLanding(): JSX.Element | null {
  const pending = sessionStorage.getItem(POST_LOGIN_REDIRECT_KEY);
  const [searchParams] = useSearchParams();
  // A present-but-empty `?q=`/`?goto=` (e.g. a link with a blank query) must
  // not defer the redirect forever: QuickNav's own initial-params effect
  // already no-ops on an empty value (`if (!q && !goto) return`), so nothing
  // would ever clear the param and this component would sit blank
  // indefinitely on `.has()` alone. Require an actual non-blank value.
  const hasDeepLinkSearch = ["goto", "q"].some((key) =>
    Boolean(searchParams.get(key)?.trim()),
  );
  return pending || hasDeepLinkSearch ? null : <Navigate to="/dashboard" replace />;
}

/**
 * Layout guard honouring the `CSM_PORTAL_FEATURE_OVERRIDES` runtime config, so
 * a direct, pinned or shared link can't reach a page the deployment restricts.
 *
 * A `wip` page renders the shared "coming soon" message in place — the URL
 * survives and the wording matches the nav's "work in progress" tooltip. The
 * exception is a page that already renders a more specific unavailable message
 * of its own (`rendersOwnWipPage`), which is let through rather than downgraded
 * to the generic one.
 *
 * A `hidden` page has no nav entry at all, so there is nothing to stay
 * consistent with and the link is bounced to the first destination this
 * deployment does offer. That target is never assumed to exist: a config that
 * hides everything, or that hides the target itself, falls through to `/404`,
 * which sits outside this guard and so cannot bounce back here.
 *
 * The path resolves to the most specific nav node, so restricting a section
 * does not restrict a finished tab inside it (and vice versa).
 */
function FeatureRouteGuard(): JSX.Element {
  const { pathname } = useLocation();
  const access = usePortalAccess();
  const node = navNodeForPath(pathname);
  // An admin's own Feature Preview toggles (browser-local, see
  // featurePreview.ts) can promote a hidden/WIP page to enabled for them
  // alone -- never for any other caller, and never touching the deployment
  // config itself.
  const { overrides } = useFeaturePreviewOverrides(useSafeCurrentUserId());
  // Per-user: a page the user's roles don't unlock (e.g. Operations for a
  // view-only role) is hidden the same way a deployment-hidden page is.
  const state = featureStateForPath(pathname, access, overrides);

  if (state === "hidden") {
    const fallback = firstEnabledDestination(access, overrides);
    const samePath = fallback !== undefined && fallback.split(/[?#]/)[0] === pathname;
    return <Navigate to={!fallback || samePath ? "/404" : fallback} replace />;
  }

  if (state === "wip" && !node?.rendersOwnWipPage) {
    const label = node?.label ?? "This section";
    return (
      <CsmComingSoonPage
        title={label}
        description={`${label} is still a work in progress and isn't available yet.`}
      />
    );
  }

  return <Outlet />;
}

/**
 * Redirects a legacy path to its new home, preserving the query string, the
 * hash and, for a detail path (`/accounts/:id`, `/projects/:id` → under
 * `/customers`), the id. Exists only so old pinned/deep links survive a menu
 * move (Accounts+Projects → Customers, Products → Settings ▸ Product catalogue).
 */
function LegacyDetailRedirect({ to }: { to: string }): JSX.Element {
  const { id } = useParams();
  // Preserve any query/hash so legacy deep links (e.g. /accounts/:id?tab=…#…)
  // keep their context through the compatibility redirect.
  const { search, hash } = useLocation();
  const target = id ? `${to}/${id}` : to;
  return <Navigate to={`${target}${search}${hash}`} replace />;
}

/**
 * Redirects a legacy Settings path (`/admin/users`, `/admin/roles`, ...) to
 * its `/admin/user-management/*` home, forwarding whatever `location.state`
 * the caller navigated here with. A bare `<Navigate to={...} replace />`
 * (as `LegacyDetailRedirect` above uses) has no `state` prop bound to the
 * incoming navigation — it would silently drop a dashboard widget's own
 * `state: { from }` click-through on this exact hop, which is exactly the
 * state `CsmAdminLayout`'s Back button (and `CsmUsersPage`'s own profile-page
 * hand-off) depend on to work end to end.
 */
function LegacySettingsRedirect({ to }: { to: string }): JSX.Element {
  const { state } = useLocation();
  return <Navigate to={to} state={state} replace />;
}

/** The app's root: signals the boot loading screen once React has mounted,
 * then renders the providers and every route. */
export default function App(): JSX.Element {
  // Signals the index.html boot loading screen that React has mounted and
  // taken over rendering, so it can remove itself. Not gated on auth/data —
  // the loading screen's job is only to cover "JS not yet running", not
  // "signed-in and ready".
  useAppMountedSignal();

  return (
    <LoaderProvider>
      <ErrorBannerProvider>
        <SuccessBannerProvider>
          <ErrorPageProvider>
            <PostLoginRedirectConsumer />
            <Routes>
              <Route
                path="/401"
                element={
                  <ErrorLayout>
                    <Error401Page />
                  </ErrorLayout>
                }
              />
              <Route
                path="/403"
                element={
                  <ErrorLayout>
                    <Error403Page />
                  </ErrorLayout>
                }
              />
              <Route
                path="/404"
                element={
                  <ErrorLayout>
                    <Error404Page />
                  </ErrorLayout>
                }
              />

              {/* Standalone full-screen wallboard/kiosk view of the
                  cs-overview dashboard — real sign-in required (still
                  routed through AuthGuard), but no portal chrome at all:
                  no header, sidebar, banners, or dashboard switcher, just
                  this one page. Deliberately its own AuthGuard instance
                  (`bare`) and OUTSIDE FeatureRouteGuard — it has no nav
                  entry to be WIP-gated against, unlike every route in the
                  main authenticated block below. See
                  CsMonitorDashboardPage.tsx's own doc comment. */}
              <Route element={<AuthGuard bare />}>
                <Route
                  path="cs-monitor-dashboard"
                  element={<CsMonitorDashboardPage />}
                />
              </Route>

              <Route element={<AuthGuard />}>
                <Route element={<FeatureRouteGuard />}>
                  <Route path="/" element={<RootLanding />} />

                  {/* PLG Customer Success Portal. Its pages, API hooks and nav
                      section live under features/plg — this is the only line of
                      csm-portal's routing the merge touches.
                      */}
                  {plgRoutes()}

                  {/* WSO2 Cloud organisation and user management. Pages and
                      nav section live under features/csm-wso2-cloud. */}
                  {wso2CloudRoutes()}

                  {/* Customers — Accounts + Projects under one tabbed section.
                      BFF-backed pages (entity-service search + by-id endpoints).
                      Detail pages render full-width (outside the tab layout). */}
                  <Route path="customers" element={<CsmCustomersLayout />}>
                    <Route
                      index
                      element={<SectionIndexRedirect sectionId="customers" />}
                    />
                    <Route path="accounts" element={<CsmAccountsPage />} />
                    <Route path="projects" element={<CsmProjectsPage />} />
                  </Route>
                  <Route path="team-schedule" element={<CsmTeamSchedulePage />} />
                  <Route path="skills" element={<CsmSkillsPage />} />
                  <Route
                    path="customers/accounts/:id"
                    element={<CsmAccountDetailPage />}
                  />
                  <Route
                    path="customers/projects/:id"
                    element={<CsmProjectDetailPage />}
                  />

                  {/* Legacy paths kept alive so pinned/deep links don't 404. */}
                  <Route
                    path="accounts"
                    element={<Navigate to="/customers/accounts" replace />}
                  />
                  <Route
                    path="accounts/:id"
                    element={<LegacyDetailRedirect to="/customers/accounts" />}
                  />
                  <Route
                    path="projects"
                    element={<Navigate to="/customers/projects" replace />}
                  />
                  <Route
                    path="projects/:id"
                    element={<LegacyDetailRedirect to="/customers/projects" />}
                  />

                  {/* Administration — "User management" groups the
                      Users/Roles/Groups/Teams/Permissions directory pages
                      (Users/Roles/Groups/Teams are real, Permissions is still
                      WIP) behind a tile-grid landing page; Dashboards is a
                      sibling tab. */}
                  <Route path="admin" element={<CsmAdminLayout />}>
                    <Route
                      index
                      element={<SectionIndexRedirect sectionId="admin" />}
                    />
                    <Route
                      path="user-management"
                      element={<CsmUserManagementLandingPage />}
                    />
                    <Route path="user-management/users" element={<CsmUsersPage />} />
                    <Route path="user-management/roles" element={<CsmRolesPage />} />
                    <Route path="user-management/groups" element={<CsmGroupsPage />} />
                    <Route path="user-management/teams" element={<CsmTeamsPage />} />
                    <Route
                      path="user-management/escalation-access"
                      element={<CsmEscalationAccessPage />}
                    />
                    <Route
                      path="user-management/permissions"
                      element={
                        <CsmComingSoonPage
                          title="Permissions"
                          description="Fine-grained permission catalog and assignment view."
                          blockedOn="csm-portal/backend permissions endpoints"
                        />
                      }
                    />
                    {/* Dashboard builder — admin-role-gated, unlike every
                        sibling tab above (see DashboardBuilderRouteGuard's
                        own doc comment for why). Persists to localStorage
                        only; there is no backend behind this feature. */}
                    <Route path="dashboards" element={<DashboardBuilderRouteGuard />}>
                      <Route index element={<CsmDashboardBuilderListPage />} />
                      {/* Before the ":draftId" wildcard: "shared" is a
                          literal segment, and react-router would otherwise
                          match it as a draft id. */}
                      <Route path="shared" element={<CsmDashboardSharedConfigPage />} />
                      <Route path="new" element={<CsmDashboardBuilderEditorPage />} />
                      <Route path=":draftId" element={<CsmDashboardBuilderEditorPage />} />
                    </Route>
                    <Route path="banners" element={<CsmBannersRouteGuard />}>
                      <Route index element={<CsmBannersPage />} />
                    </Route>
                    <Route path="sla-engine" element={<CsmSlaEngineRouteGuard />}>
                      <Route index element={<CsmSlaEnginePage />} />
                    </Route>
                    <Route path="audit-log" element={<CsmAuditLogRouteGuard />}>
                      <Route index element={<CsmAuditLogPage />} />
                    </Route>
                    <Route path="internal-accounts" element={<CsmInternalAccountsRouteGuard />}>
                      <Route index element={<CsmInternalAccountsPage />} />
                      <Route path=":accountId" element={<CsmInternalAccountDetailPage />} />
                      <Route
                        path=":accountId/projects/:projectId"
                        element={<CsmInternalProjectDetailPage />}
                      />
                    </Route>
                    {/* Product catalogue: the data behind the public Support
                        Matrix and Release Matrix. Catalogue managers only. */}
                    <Route path="product-catalog" element={<ProductCatalogRouteGuard />}>
                      <Route element={<ProductsLayout />}>
                        {/* The first catalogue tab this person may open: a deployment can hide
                            Products and keep Release lines through feature overrides. */}
                        <Route index element={<SectionIndexRedirect sectionId="admin.product-catalog" />} />
                        <Route path="products" element={<ProductCatalogPage />} />
                        <Route path="services" element={<CatalogProductNamesPage productClass="service" />} />
                        <Route path="apps" element={<CatalogProductNamesPage productClass="internal_app" />} />
                        <Route path="release-lines" element={<ReleaseLinesPage />} />
                      </Route>
                    </Route>
                  </Route>

                  {/* Legacy Settings paths kept alive so a pinned/deep link to
                      the pre-"User management" layout doesn't dead-end. Not
                      requested explicitly — a judgment call to match the
                      /accounts, /projects legacy-redirect convention above;
                      revert this block alone if unwanted. */}
                  <Route
                    path="admin/users"
                    element={<LegacySettingsRedirect to="/admin/user-management/users" />}
                  />
                  <Route
                    path="admin/roles"
                    element={<LegacySettingsRedirect to="/admin/user-management/roles" />}
                  />
                  <Route
                    path="admin/groups"
                    element={<LegacySettingsRedirect to="/admin/user-management/groups" />}
                  />
                  <Route
                    path="admin/teams"
                    element={<LegacySettingsRedirect to="/admin/user-management/teams" />}
                  />
                  <Route
                    path="admin/permissions"
                    element={<LegacySettingsRedirect to="/admin/user-management/permissions" />}
                  />

                  {/* Role/group/team member lists, one level below the
                      directory pages above. Not admin-permission-gated:
                      standing project rule is to show the action and let the
                      backend reject it, never gate in the frontend. Left at
                      their original /admin/<kind>/:id paths — out of scope
                      for the User management nesting above — so every
                      `routeBase="/admin/roles"` etc. link elsewhere in the app
                      keeps working unchanged. */}
                  <Route path="admin/roles/:id" element={<RoleMembersPage />} />
                  <Route path="admin/groups/:id" element={<GroupMembersPage />} />
                  <Route path="admin/teams/:id" element={<TeamMembersPage />} />

                  {/* Person profile — reachable by clicking any user reference
                      (case creator, assignee, watchers, comment authors,
                      attachment uploaders). Keyed on the user id (not the
                      email): most `UserReference` sites don't resolve an id
                      themselves, so `UserRefLink` only ever links once one is
                      known or resolved (see useResolvedUserId). Not
                      admin-gated: any signed-in CS engineer can look up any
                      user. */}
                  <Route
                    path="people/:id"
                    element={<UserProfilePage />}
                  />

                  {/* Dashboard selection is a real path segment
                      (`/dashboard/:dashboardId`), and — for a team-based
                      dashboard (a dashboard config's own `isTeamBased` flag) —
                      the selected team is a SECOND path segment
                      (`/dashboard/:dashboardId/:teamId`), since both are a
                      genuinely different content set from one another, not a
                      panel switch on the same view. The bare `/dashboard`
                      index still renders CsmDashboardPage itself: which
                      dashboard/team to default to depends on data that isn't
                      loaded yet at route-match time (the dashboard list, the
                      signed-in user's own team) — see the page's own doc
                      comment — so it resolves that itself and then replaces
                      the URL with the canonical one-or-two-segment path once
                      it can, rather than a synchronous route redirect here. */}
                  {/* The Dashboards tab strip (CsmDashboardsLayout) sits above
                      these as a pathless layout, so every URL stays the same.
                      The static "my"/"shared" segments outrank
                      ":dashboardId" in React Router. Who may open My and
                      Shared Dashboards is their nav nodes' `requires`,
                      applied by FeatureRouteGuard. */}
                  <Route element={<CsmDashboardsLayout />}>
                    <Route path="dashboard" element={<CsmDashboardPage />} />
                    <Route path="dashboard/:dashboardId" element={<CsmDashboardPage />} />
                    <Route
                      path="dashboard/:dashboardId/:teamId"
                      element={<CsmDashboardPage />}
                    />
                    <Route path="dashboard/my" element={<MyDashboardsPage />} />
                    <Route path="dashboard/my/:dashboardId" element={<MyDashboardsPage />} />
                    {/* Lead-only (canViewProductDiscussionDashboard, its nav node's
                        `requires`); the static segment outranks :dashboardId. */}
                    <Route path="dashboard/product-discussions" element={<ProductDiscussionDashboardPage />} />
                    <Route path="dashboard/shared" element={<SharedDashboardsPage />} />
                    <Route path="dashboard/shared/:dashboardId" element={<SharedDashboardsPage />} />
                    {/* A dashboard's link (DASHBOARD_LINK_PATH): opens it and
                        replaces itself with the dashboard. */}
                    <Route path="dashboard/shared/link/:linkId" element={<OpenDashboardLinkPage />} />
                  </Route>
                  {/* Generating a dashboard is its own page, outside the tab
                      strip (its Back button goes first); static "new"
                      outranks "my/:dashboardId". */}
                  <Route path="dashboard/my/new" element={<GenerateDashboardPage />} />
                  <Route path="dashboard/my/:dashboardId/edit" element={<EditCustomDashboardPage />} />
                  {/* Dashboard widget "View more" preview — :previewSlug is
                      one of WIDGET_RESOURCE_CONFIG's own previewSlug values
                      (e.g. "cases"), resolved back to a resourceType by
                      resourceTypeForPreviewSlug. Distinct from the resource's
                      own real list route (e.g. /cases). Under its own
                      "preview" prefix, not directly under /dashboard/:x —
                      that shape collides with /dashboard/:dashboardId above
                      (both a single dynamic segment at the same depth; only
                      one of two same-shape sibling routes can ever match a
                      given value, so they can't share it). */}
                  <Route
                    path="dashboard/preview/:previewSlug"
                    element={<DashboardWidgetPreviewPage />}
                  />
                  <Route path="cases" element={<CsmCasesPage />} />
                  <Route
                    path="cases/new"
                    element={
                      <RequireWriteAccess to="/cases">
                        <CsmCaseCreatePage />
                      </RequireWriteAccess>
                    }
                  />
                  <Route
                    path="cases/:caseId"
                    element={<CaseDetailRouteSync kind="case" />}
                  />
                  <Route
                    path="product-discussions/:id"
                    element={<CaseDetailRouteSync kind="product_discussion" paramName="id" />}
                  />

                  {/* A project's chat sessions ("Conversations" sub-tab of
                      Work items) each get a dedicated detail page, flat at
                      the top level like /cases/:caseId rather than nested
                      under /customers/projects/:id — matching how every
                      other work-item type (service requests, change
                      requests, engagements, ...) routes below. */}
                  <Route path="conversations/:id" element={<ConversationDetailPage />} />

                  {/* Operations' own Service requests / Change requests /
                      Incidents / Problems switch is a real path segment
                      (`/operations/:tab`) rather than `?tab=` — see
                      `usePathSectionTabs` — since it's a genuinely different
                      content set each time, not a panel switch on the same
                      record. The bare `/operations` index also still handles
                      an OLD `?tab=` link (this section's shape before this
                      change): `LegacyQueryTabRedirect` translates it to the
                      new path form, or lands on the first usable tab if
                      there's no `?tab=` at all. An old link to the
                      standard changes tab (`?tab=standard_changes`, or the
                      `/operations/standard-changes` path) lands on
                      Standard changes inside Change requests
                      (`OperationsLegacyRedirects`). */}
                  <Route path="operations">
                    <Route index element={<OperationsIndexRedirect />} />
                    <Route path=":tab" element={<OperationsPage />} />
                    {/* Reached from the "Stop calls" links in Google Chat
                        cards; deliberately in no menu. */}
                    <Route path="call-alerts/stop" element={<StopCallAlertsPage />} />
                    <Route
                      path="service-requests/new"
                      element={
                        <RequireWriteAccess to="/operations">
                          <CreateServiceRequestPage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route
                      path="service-requests/:caseId"
                      element={<CaseDetailRouteSync kind="service_request" />}
                    />
                    <Route
                      path="change-requests/new"
                      element={
                        <RequireWriteAccess to="/operations">
                          <CreateChangeRequestPage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route
                      path="change-requests/:id"
                      element={<CaseDetailRouteSync kind="change_request" paramName="id" />}
                    />
                    <Route
                      path="incidents/new"
                      element={
                        <RequireWriteAccess to="/operations">
                          <CreateIncidentPage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route
                      path="incidents/:id"
                      element={<CaseDetailRouteSync kind="incident" paramName="id" />}
                    />
                    <Route path="incident-tasks/:id" element={<IncidentTaskDetailPage />} />
                    <Route path="alerts/:id" element={<SreAlertDetailPage />} />
                    <Route
                      path="alert-mute-rules/new"
                      element={
                        <RequireWriteAccess to="/operations/alert-mute-rules">
                          <AlertMuteRuleFormPage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route path="alert-mute-rules/:id" element={<AlertMuteRuleDetailPage />} />
                    <Route
                      path="alert-mute-rules/:id/edit"
                      element={
                        <RequireWriteAccess to="/operations/alert-mute-rules">
                          <AlertMuteRuleFormPage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route
                      path="problems/new"
                      element={
                        <RequireWriteAccess to="/operations">
                          <CreateProblemPage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route path="problems/:id" element={<ProblemDetailPage />} />
                    <Route
                      path="outages/new"
                      element={
                        <RequireWriteAccess to="/operations">
                          <CreateOutagePage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route path="outages/:id" element={<OutageDetailPage />} />
                    <Route path="standard-changes" element={<StandardChangesPathRedirect />} />
                    <Route path="standard-changes/:id" element={<StandardChangeTemplateDetailPage />} />
                    <Route path="standard-change-proposals/:id" element={<StandardChangeProposalPage />} />
                  </Route>

                  <Route path="engagements" element={<CsmEngagementsPage />} />
                  <Route
                    path="engagements/new"
                    element={
                      <RequireWriteAccess to="/engagements">
                        <CsmEngagementCreatePage />
                      </RequireWriteAccess>
                    }
                  />
                  <Route
                    path="engagements/:caseId"
                    element={<CaseDetailRouteSync kind="engagement" />}
                  />
                  <Route path="allocations" element={<CsmAllocationsPage />} />
                  <Route
                    path="allocations/:allocationId"
                    element={<CsmAllocationDetailPage />}
                  />
                  <Route path="updates" element={<CsmUpdatesPage />} />
                  {/* Security Center's own Security reports / Vulnerabilities
                      switch — same path-segment + legacy-`?tab=`-redirect
                      treatment as Operations above. */}
                  <Route path="security-center">
                    <Route
                      index
                      element={
                        <LegacyQueryTabRedirect
                          sectionId="security-center"
                          basePath="/security-center"
                        />
                      }
                    />
                    <Route path=":tab" element={<CsmSecurityCenterPage />} />
                    <Route
                      path="reports/new"
                      element={
                        <RequireWriteAccess to="/security-center">
                          <CreateSecurityReportPage />
                        </RequireWriteAccess>
                      }
                    />
                    <Route
                      path="vulnerabilities/:id"
                      element={<ProductVulnerabilityDetailPage />}
                    />
                    <Route
                      path="security-reports/:caseId"
                      element={<CaseDetailRouteSync kind="security_report_analysis" />}
                    />
                  </Route>
                  <Route path="time-cards" element={<CsmTimeCardsPage />} />
                  <Route path="announcements" element={<CsmAnnouncementsPage />} />
                  <Route
                    path="announcements/new"
                    element={
                      <RequireWriteAccess to="/announcements" capability="canCreateAnnouncement">
                        <CsmAnnouncementCreatePage />
                      </RequireWriteAccess>
                    }
                  />
                  <Route
                    path="announcements/:caseId"
                    element={<CaseDetailRouteSync kind="announcement" />}
                  />
                  <Route path="approvals" element={<CsmApprovalsPage />} />
                  <Route path="approvals/:approvalId" element={<CsmApprovalDetailPage />} />

                  {/* Help — static, bundled Markdown docs, all rendered on
                      one scrollable page with a table of contents at the top
                      (see HelpPage). Every topic is an in-page anchor rather
                      than its own route, so unlike Customers/Settings above
                      there is nothing to redirect an index route to. */}
                  <Route path="help" element={<HelpPage />} />

                  <Route path="knowledge" element={<CsmKBArticlesLayout />}>
                    <Route index element={<Navigate to="all" replace />} />
                    <Route path="all" element={<CsmKBArticlesAllPage />} />
                    <Route path="my-articles" element={<CsmKBArticlesListPage />} />
                    <Route path="my-articles/new" element={<CsmKBArticleEditorPage />} />
                    <Route path="my-articles/:id" element={<CsmKBArticleEditorPage />} />
                    <Route path="my-articles/:id/history" element={<CsmKBArticleHistoryDetailPage />} />
                    <Route path="to-review" element={<CsmKBReviewQueuePage />} />
                    <Route path="admin" element={<CsmKBAdminPage />} />
                  </Route>

                  {/* The product catalogue was a top-level "Products" section
                      until it moved to Settings ▸ Product catalogue; its old
                      links land on the new pages, query string and hash
                      included (LegacyDetailRedirect, with no :id here). */}
                  <Route
                    path="products"
                    element={<LegacyDetailRedirect to="/admin/product-catalog/products" />}
                  />
                  <Route
                    path="products/catalogue"
                    element={<LegacyDetailRedirect to="/admin/product-catalog/products" />}
                  />
                  <Route
                    path="products/release-lines"
                    element={<LegacyDetailRedirect to="/admin/product-catalog/release-lines" />}
                  />

                  {/* Usage Metrics and Customer Health are gated by their own
                      flags, not isSplAudience. Usage Metrics also goes to
                      cs_engineer/admin and the dedicated usage_metrics_viewer
                      role (canViewUsageMetrics); Customer Health to
                      cs_engineer/admin as well as viewer
                      (canViewCustomerHealth) — see each flag's own doc
                      comment. */}
                  <Route path="usage-metrics" element={<UsageMetricsTabsPage />} />
                  {/* Tools: browser-only utilities; the open tool is the path segment. */}
                  <Route path="tools/:toolId?" element={<CsmToolsPage />} />

                  <Route
                    path="customer-health"
                    element={<CustomerHealthDashboardPage />}
                  />
                  <Route
                    path="customer-health/account/:accountId"
                    element={<CustomerHealthDetailPage />}
                  />

                  {/* Project reports, launched from a project's own detail page. */}
                  <Route
                    path="customers/projects/:projectId/sla-report/:sysId"
                    element={<SlaReportPage />}
                  />
                  <Route
                    path="customers/projects/:projectId/timelogs-report"
                    element={<TimelogsReportPage />}
                  />
                  <Route
                    path="customers/projects/:projectId/cs-report/:sysId"
                    element={<CsReportPage />}
                  />
                </Route>
              </Route>

              <Route
                path="*"
                element={
                  <ErrorLayout>
                    <Error404Page />
                  </ErrorLayout>
                }
              />
            </Routes>
          </ErrorPageProvider>
        </SuccessBannerProvider>
      </ErrorBannerProvider>
    </LoaderProvider>
  );
}
