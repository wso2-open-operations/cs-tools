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

/**
 * Maximum pagination `limit` the backend currently accepts on search endpoints.
 * TEMPORARY: the backend hard-caps the limit at 50 — requests with a larger
 * value are rejected, so every search payload must stay at or below this. Was
 * 100. Raise this back once the backend lifts the cap; it is the single point
 * of revert for that change.
 */
export const BE_MAX_PAGE_LIMIT = 50;

// Constants for API-related query keys.
export const ApiQueryKeys = {
  PROJECTS: "projects",
  BACKEND_PROJECT_CASES_SEARCH: "backend-project-cases-search",
  PROJECT_DETAILS: "project-details",
  PROJECT_FEATURES: "project-features",
  SUPPORT_STATS: "support-stats",
  CASE_CREATION_METADATA: "case-creation-metadata",
  CASES_STATS: "cases-stats",
  DASHBOARD_STATS: "dashboard-stats",
  PROJECT_STATS: "project-stats",
  PROJECT_CASES: "project-cases",
  CASE_DETAILS: "case-details",
  CASE_COMMENTS: "case-comments",
  CASE_ATTACHMENTS: "case-attachments",
  CHAT_HISTORY: "chat-history",
  CONVERSATIONS_SEARCH: "conversations-search",
  CONVERSATION_MESSAGES: "conversation-messages",
  CONVERSATION_STATS: "conversation-stats",
  CONVERSATION_SUMMARY: "conversation-summary",
  CONVERSATION_RECOMMENDATIONS_SEARCH: "conversation-recommendations-search",
  DEPLOYMENTS: "deployments",
  DEPLOYMENT_ATTACHMENTS: "deployment-attachments",
  PRODUCTS: "products",
  PRODUCT_VERSIONS_SEARCH: "product-versions-search",
  PROJECTS_BY_PRODUCT_VERSION: "projects-by-product-version",
  DEPLOYMENT_PRODUCTS: "deployment-products",
  TIME_TRACKING_STATS: "time-tracking-stats",
  RECOMMENDED_UPDATE_LEVELS: "recommended-update-levels",
  PRODUCT_UPDATE_LEVELS: "product-update-levels",
  PRODUCT_VULNERABILITY: "product-vulnerability",
  PRODUCT_VULNERABILITIES_SEARCH: "product-vulnerabilities-search",
  PRODUCT_VULNERABILITIES_META: "product-vulnerabilities-meta",
  CASE_CALL_REQUESTS: "case-call-requests",
  CASE_TASKS: "case-tasks",
  TASK_DETAILS: "task-details",
  ALERT_DETAILS: "alert-details",
  SMART_ALERT_DETAILS: "smart-alert-details",
  PROJECT_CONTACTS: "project-contacts",
  PROJECT_ONBOARDING_STEPS: "project-onboarding-steps",
  PROJECT_REGISTRY_TOKENS: "project-registry-tokens",
  ACCOUNT_REGIONS: "account-regions",
  TIME_TRACKING_DETAILS: "time-tracking-details",
  TIME_CARDS_SEARCH: "time-cards-search",
  CASE_TIME_CARDS_SEARCH: "case-time-cards-search",
  TIME_SHEETS_SEARCH: "time-sheets-search",
  TIME_CARD_APPROVAL_QUEUE: "time-card-approval-queue",
  TIME_CARD_ALL: "time-card-all",
  PROJECT_DEPLOYMENT_DETAILS: "project-deployment-details",
  UPDATE_LEVELS_SEARCH: "update-levels-search",
  CHANGE_REQUESTS: "change-requests",
  CHANGE_REQUEST_DETAILS: "change-request-details",
  CHANGE_REQUEST_APPROVALS: "change-request-approvals",
  CHANGE_REQUEST_COMMENTS: "change-request-comments",
  CHANGE_REQUEST_STATS: "change-request-stats",
  CHANGE_REQUEST_LINK_OPTIONS: "change-request-link-options",
  INCIDENTS: "incidents",
  INCIDENT_DETAILS: "incident-details",
  INCIDENT_CREATE_DEFAULTS: "incident-create-defaults",
  SPECIALIST_HANDOFF_TEAMS: "specialist-handoff-teams",
  INCIDENT_COMMENTS: "incident-comments",
  INCIDENT_ACTIVITIES: "incident-activities",
  PROBLEMS: "problems",
  PROBLEM_DETAILS: "problem-details",
  OUTAGES: "outages",
  OUTAGE_DETAILS: "outage-details",
  OUTAGE_METADATA: "outage-metadata",
  OUTAGE_COMMUNICATIONS: "outage-communications",
  ALERT_MUTE_RULES: "alert-mute-rules",
  SRE_ALERTS: "sre-alerts",
  SRE_ALERT_DETAILS: "sre-alert-details",
  SRE_ALERT_FACETS: "sre-alert-facets",
  INCIDENT_DEPLOYMENT_ALERTS: "incident-deployment-alerts",
  INCIDENT_SMART_INCIDENT: "incident-smart-incident",
  GROUPS_SEARCH: "groups-search",
  ATTACHMENT_LIMITS: "attachment-limits",
  GROUP_DETAILS: "group-details",
  IT_SERVICES_SEARCH: "it-services-search",
  IT_SERVICE_NAMES: "it-service-names",
  IT_SERVICES_BY_IDS: "it-services-by-ids",
  SERVICE_OFFERINGS_SEARCH: "service-offerings-search",
  CONFIGURATION_ITEMS_SEARCH: "configuration-items-search",
  USERS_SEARCH_BY_NAME: "users-search-by-name",
  CASES_SEARCH_FOR_SELECT: "cases-search-for-select",
  INCIDENTS_SEARCH_FOR_SELECT: "incidents-search-for-select",
  CHANGE_REQUESTS_SEARCH_FOR_SELECT: "change-requests-search-for-select",
  PROBLEMS_SEARCH_FOR_SELECT: "problems-search-for-select",
  SERVICE_REQUESTS_SEARCH_FOR_SELECT: "service-requests-search-for-select",
  CATALOGS_SEARCH: "catalogs-search",
  CATALOG_ITEM_VARIABLES: "catalog-item-variables",
  REGISTRY_TOKENS_SEARCH: "registry-tokens-search",
  INTEGRATION_USERS: "integration-users",
  METADATA: "metadata",
  PROJECT_USAGE_STATS: "project-usage-stats",
  DEPLOYMENT_INSTANCES_SEARCH: "deployment-instances-search",
  DEPLOYED_PRODUCT_INSTANCES_SEARCH: "deployed-product-instances-search",
  PROJECT_INSTANCES_SEARCH: "project-instances-search",
  PROJECT_INSTANCE_USAGES: "project-instance-usages",
  DEPLOYED_PRODUCT_INSTANCE_USAGES: "deployed-product-instance-usages",
  DEPLOYMENT_INSTANCE_USAGES: "deployment-instance-usages",
  PROJECT_INSTANCE_METRICS: "project-instance-metrics",
  DEPLOYMENT_INSTANCE_METRICS: "deployment-instance-metrics",
  DEPLOYED_PRODUCT_INSTANCE_METRICS: "deployed-product-instance-metrics",
  CSM_ABT_DASHBOARD: "csm-abt-dashboard",
  CSM_CASES: "csm-cases",
  CSM_KB_ARTICLES: "csm-kb-articles",
  CSM_KB_ARTICLE_DETAIL: "csm-kb-article-detail",
  CSM_ANNOUNCEMENTS: "csm-announcements",
  CSM_ANNOUNCEMENT_REGISTRY: "csm-announcement-registry",
  CSM_ANNOUNCEMENT_EXCLUDED_PROJECT_KEYS: "csm-announcement-excluded-project-keys",
  ANNOUNCEMENT_REQUEST_DETAIL: "announcement-request-detail",
  ANNOUNCEMENT_REQUESTS_SEARCH: "announcement-requests-search",
  ANNOUNCEMENT_REQUEST_UPDATES: "announcement-request-updates",
  ANNOUNCEMENT_REQUEST_DELIVERIES: "announcement-request-deliveries",
  APPROVAL_REQUESTS_SEARCH: "approval-requests-search",
  APPROVAL_REQUEST_DETAIL: "approval-request-detail",
  CSM_CASE_COUNTS: "csm-case-counts",
  CSM_DASHBOARD_WIDGET_DATA: "csm-dashboard-widget-data",
  CSM_DASHBOARD_LIST: "csm-dashboard-list",
  CSM_DASHBOARD_DETAIL: "csm-dashboard-detail",
  CSM_DASHBOARD_FILTER_PRESETS: "csm-dashboard-filter-presets",
  CSM_DASHBOARD_SECTIONS: "csm-dashboard-sections",
  CSM_CUSTOM_DASHBOARD_LIST: "csm-custom-dashboard-list",
  CSM_CUSTOM_DASHBOARD_DETAIL: "csm-custom-dashboard-detail",
  CSM_CUSTOM_DASHBOARD_SHARES: "csm-custom-dashboard-shares",
  CSM_CUSTOM_DASHBOARD_TEAM_SHARES: "csm-custom-dashboard-team-shares",
  CSM_CUSTOM_DASHBOARD_LINK: "csm-custom-dashboard-link",
  CSM_SHARED_DASHBOARD_LIST: "csm-shared-dashboard-list",
  CSM_SHARED_DASHBOARD_DETAIL: "csm-shared-dashboard-detail",
  CSM_TEAMS: "csm-teams",
  CSM_CASE_DETAIL: "csm-case-detail",
  CSM_CASE_COMMENTS: "csm-case-comments",
  CSM_CASE_ATTACHMENTS: "csm-case-attachments",
  CSM_CASE_ACTIVITIES: "csm-case-activities",
  CSM_CASE_ESCALATIONS: "csm-case-escalations",
  CSM_CASE_FEEDBACK: "csm-case-feedback",
  WORK_ITEM_SLAS: "work-item-slas",
  CSM_CASE_CHILDREN: "csm-case-children",
  CSM_CASE_LINKED_INCIDENTS: "csm-case-linked-incidents",
  CSM_CASE_PRODUCT_WORK_ITEMS: "csm-case-product-work-items",
  CSM_PRODUCT_WORK_ITEM: "csm-product-work-item",
  // Separate roots (not under the detail's key) so the detail's polling and invalidation never touch them.
  CSM_PRODUCT_WORK_ITEM_CONTENT: "csm-product-work-item-content",
  CSM_PRODUCT_WORK_ITEM_ASSET: "csm-product-work-item-asset",
  CSM_PRODUCT_DISCUSSION_LINK_SEARCH: "csm-product-discussion-link-search",
  CSM_PRODUCT_DISCUSSION_DASHBOARD: "csm-product-discussion-dashboard",
  CSM_PRODUCT_DISCUSSION_QUICK_SEARCH: "csm-product-discussion-quick-search",
  CSM_INCIDENT_TASKS: "csm-incident-tasks",
  CSM_INCIDENT_TASK_DETAILS: "csm-incident-task-details",
  CSM_CASE_SEARCH_BY_QUERY: "csm-case-search-by-query",
  CSM_CASE_UPDATE_REQUEST_TEMPLATES: "csm-case-update-request-templates",
  CSM_PROJECTS: "csm-projects",
  CSM_PROJECT_DETAIL: "csm-project-detail",
  CSM_PROJECT_METADATA: "csm-project-metadata",
  CSM_ACCOUNTS: "csm-accounts",
  CSM_ACCOUNT_DETAIL: "csm-account-detail",
  CSM_ACCOUNT_PROJECTS: "csm-account-projects",
  CSM_SEARCH: "csm-search",
  CSM_NOTIFICATIONS: "csm-notifications",
  CSM_ADMIN_USERS: "csm-admin-users",
  CSM_ADMIN_USER_DETAIL: "csm-admin-user-detail",
  CSM_ADMIN_ROLES: "csm-admin-roles",
  CSM_ADMIN_ROLE_DETAIL: "csm-admin-role-detail",
  CSM_ADMIN_GROUPS: "csm-admin-groups",
  CSM_ADMIN_GROUP_DETAIL: "csm-admin-group-detail",
  CSM_ADMIN_TEAMS: "csm-admin-teams",
  CSM_ADMIN_TEAM_DETAIL: "csm-admin-team-detail",
  CSM_ADMIN_TEAM_MEMBERS: "csm-admin-team-members",
  CSM_ADMIN_PERMISSIONS: "csm-admin-permissions",
  CSM_ADMIN_CASE_DEESCALATORS: "csm-admin-case-deescalators",
  CSM_ADMIN_AUDIT_LOG: "csm-admin-audit-log",
  CSM_ADMIN_AUDIT_TABLES: "csm-admin-audit-tables",
  CSM_ADMIN_AUDIT_TABLE_COLUMNS: "csm-admin-audit-table-columns",
  CSM_ADMIN_AUDIT_REQUESTS: "csm-admin-audit-requests",
  CSM_PRODUCT_REPO_MAPPING: "csm-product-repo-mapping",
  SAVED_FILTER_VIEWS: "saved-filter-views",
  // Product catalogue (Products section). Each hook's key is
  // [PRODUCT_CATALOG, <one of the keys below>, ...], so a saved change can refresh
  // them all by the shared first segment.
  PRODUCT_CATALOG: "product-catalog",
  PRODUCT_CATALOG_PRODUCTS: "product-catalog-products",
  PRODUCT_CATALOG_VERSIONS: "product-catalog-versions",
  PRODUCT_CATALOG_RELEASE_LINES: "product-catalog-release-lines",
} as const;

// Constants for API-related mutation keys.
export const ApiMutationKeys = {
  POST_COMMENT: ["postComment"],
  POST_CHANGE_REQUEST_COMMENT: ["postChangeRequestComment"],
  POST_INCIDENT_COMMENT: ["postIncidentComment"],
} as const;

// Constants for WebSocket communication.
export const WS_CHOREO_OAUTH2_TOKEN = "choreo-oauth2-token";
export const WS_CUSTOMER_PORTAL = "cs-customer-portal";
export const CONNECT_HANDSHAKE_TIMEOUT_MS = 25_000;

/**
 * Backoff delays (ms) between ID-token retrieval attempts inside
 * `useAuthApiClient` (`resolveIdTokenWithRetry`). Array length equals the
 * maximum number of token retrieval attempts before surfacing failure.
 */
export const TOKEN_RETRY_DELAYS_MS = [150, 300, 600, 1000] as const;

/**
 * Asgardeo SPA SDK internal error code when `getIdToken()` runs before the auth
 * client is ready (observed with `@asgardeo/auth-react`; value may change on SDK
 * upgrades — re-verify against SDK release notes if token retrieval misbehaves).
 */
export const ASGARDEO_UNAUTHENTICATED_CODE = "SPA-AUTH_CLIENT-VM-IV02";

/**
 * Synthetic error message thrown when ID token cannot be obtained after retries
 * because auth is not ready (`getIdToken` kept returning unauthenticated).
 * Used by `useGetUserDetails` and other callers to retry without treating as a
 * hard failure.
 */
export const AUTH_NOT_READY_ERROR_MESSAGE = "Authentication is not ready yet";
