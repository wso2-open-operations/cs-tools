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

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/alertcore"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/csmai"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/csmintegration"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/csmnotification"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/dashboard"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/directory"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/googledrive"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg"
	plgconfig "github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/config"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/registry"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/risk"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/updates"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/wso2cloud"
)

// main loads the configuration, builds every upstream client and handler,
// registers the routes and serves until SIGINT or SIGTERM, then shuts down
// gracefully. Invalid required configuration stops the start.
func main() {
	loadDotEnv(".env")
	middleware.ConfigureLogger()

	dashboard.SetActive(loadDashboards())

	// Reference data is resolved once, here, and then only ever read from
	// memory: the team registry (key <-> display name <-> backing group id <->
	// platform UUID) and the assignable-role allow-list are both derivable from
	// configuration alone, so nothing about them needs an upstream call on the
	// request path.
	dir := loadDirectory()

	// Real role name -> identity-provider role id mapping (ASGARDEO_ROLE_IDS),
	// a JSON object string, e.g.
	// {"example-timecard-approver-role":"11111111-1111-1111-1111-111111111111"}.
	// Keyed by the real role name (the same strings AUTH_<ROLE>_ROLES already
	// lists), not an invented portal-role key -- see directory.ParseRoleIDs's
	// own doc comment for why. Used by handlers that need a role's real
	// membership via the SCIM operations service (GET
	// /users/time-card-approvers, POST /users' own grant, GET
	// /roles/grantable below). Optional and empty by default: a real role
	// name with no entry here just means that role has no SCIM-backed
	// feature wired up in this deployment.
	roleIDsByName, err := directory.ParseRoleIDs(os.Getenv("ASGARDEO_ROLE_IDS"))
	if err != nil {
		slog.Error("invalid ASGARDEO_ROLE_IDS", "err", err)
		os.Exit(1)
	}

	// Portal-role-key -> identity-provider GROUP display name(s) mapping
	// (ASGARDEO_ROLE_GROUP_NAMES), a JSON object string, e.g.
	// {"cs_engineer":["CSM Engineers"]}. Unlike ASGARDEO_ROLE_IDS above, keyed
	// directly by the portal role's own stable key (not a real Asgardeo role
	// name), and by the group's own display NAME (not its opaque id) -- see
	// directory.ParseRoleGroupNames's own doc comment for why. Lets GetUser's
	// withPortalRoles enrichment grant a portal role from Asgardeo GROUP
	// membership instead of (or alongside) a role assignment. Optional and
	// empty by default: a portal role with no entry here simply has no group
	// that grants it.
	roleGroupNamesByKey, err := directory.ParseRoleGroupNames(os.Getenv("ASGARDEO_ROLE_GROUP_NAMES"))
	if err != nil {
		slog.Error("invalid ASGARDEO_ROLE_GROUP_NAMES", "err", err)
		os.Exit(1)
	}

	// How an approved WSO2 Cloud request is applied (WSO2_CLOUD_APPLY_MODE).
	// Empty: not connected, every approval is refused and the request stays
	// pending. dry_run: approvals are recorded without changing anything in
	// WSO2 Cloud, with sample subscriptions (local and test stacks only).
	// billing_api: upgrades go through the billing admin API of the request's
	// region (WSO2_CLOUD_REGIONS, then WSO2_CLOUD_<REGION>_BILLING_BASE_URL,
	// _TOKEN_URL, _CLIENT_ID and _CLIENT_SECRET per region; _SCOPES and
	// _TOKEN_RESOURCE optional).
	wso2Cloud, err := wso2cloud.FromEnv(os.Getenv)
	if err != nil {
		slog.Error("invalid WSO2 Cloud configuration", "err", err)
		os.Exit(1)
	}
	if wso2Cloud.Mode == wso2cloud.ModeDryRun {
		slog.Warn("WSO2_CLOUD_APPLY_MODE is dry_run: approved WSO2 Cloud requests are recorded without being applied")
	}
	// The Enterprise plans an upgrade may ask for, per product. WSO2 Cloud has
	// no endpoint that lists them.
	wso2CloudPlans, err := wso2cloud.ParsePlans(os.Getenv("WSO2_CLOUD_ENTERPRISE_PLANS"))
	if err != nil {
		slog.Error("invalid WSO2_CLOUD_ENTERPRISE_PLANS", "err", err)
		os.Exit(1)
	}

	reqTimeouts, err := loadTimeouts(os.Getenv)
	if err != nil {
		slog.Error("invalid timeout configuration", "err", err)
		os.Exit(1)
	}

	// integrations/csm-ai-integration-service makes the generator's model
	// calls when CSM_AI_INTEGRATION_SERVICE_BASE_URL is set (see below).
	aiCfg, err := loadAIIntegrationConfig(os.Getenv)
	if err != nil {
		slog.Error("invalid AI integration service configuration", "err", err)
		os.Exit(1)
	}
	// Per-user limits on POST /dashboards/generate: each call is a model call.
	generateLimits, err := loadGenerateRateLimits(os.Getenv)
	if err != nil {
		slog.Error("invalid dashboard generate limit configuration", "err", err)
		os.Exit(1)
	}
	// Per-user limits on WSO2 Cloud Directory API lookups: its limit is shared by every caller.
	wso2CloudDirectoryLimits, err := loadWso2CloudDirectoryLimits(os.Getenv, len(wso2Cloud.Regions))
	if err != nil {
		slog.Error("invalid WSO2 Cloud directory limit configuration", "err", err)
		os.Exit(1)
	}
	// Per-user limits on WSO2 Cloud billing reads: each one writes a row to its audit log.
	wso2CloudBillingLimits, err := loadWso2CloudBillingReadLimits(os.Getenv)
	if err != nil {
		slog.Error("invalid WSO2 Cloud billing read limit configuration", "err", err)
		os.Exit(1)
	}
	if aiCfg.Enabled() && aiCfg.Timeout >= reqTimeouts.RESTWrite {
		slog.Warn("CSM_AI_INTEGRATION_SERVICE_TIMEOUT should be shorter than REST_WRITE_TIMEOUT",
			"aiTimeout", aiCfg.Timeout, "writeTimeout", reqTimeouts.RESTWrite)
	}

	// All upstream service clients (entity, updates, SCIM, and future notification
	// channels) authenticate as the same OAuth2 client-credentials app; only the
	// base URL and scopes differ per service.
	oauth2ClientID := mustEnv("OAUTH2_CLIENT_ID")
	oauth2ClientSecret := mustEnv("OAUTH2_CLIENT_SECRET")
	oauth2TokenURL := mustEnv("OAUTH2_TOKEN_URL")

	customerEntityCfg := entity.CustomerEntityConfig{
		BaseURL:      mustEnv("CUSTOMER_ENTITY_BASE_URL"),
		TokenURL:     oauth2TokenURL,
		ClientID:     oauth2ClientID,
		ClientSecret: oauth2ClientSecret,
		// Scopes is optional; set CUSTOMER_ENTITY_SCOPES as a comma-separated list if required.
		Scopes: splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
		// Timeout is ENTITY_SERVICE_TIMEOUT (default 60s).
		Timeout: reqTimeouts.EntityService,
	}

	customerEntityClient := entity.NewCustomerEntityClient(customerEntityCfg)

	caseHandler := handler.NewCaseHandler(customerEntityClient)
	// Optional: GIT_INTERNALS_ENABLED=true makes POST /cases/{id}/github-issues
	// forward to the entity service's product-work-items endpoint, and registers
	// the product work item read and link routes. Off (the default) leaves the
	// engineering and entity-service paths below exactly as they were.
	gitInternalsOn := loadGitInternalsEnabled()
	caseHandler.WithGitInternals(gitInternalsOn)
	// Optional: with the engineering entity service configured, "Raise internal Git issue"
	// (POST /cases/{id}/github-issues) files the issue through it rather than
	// forwarding to the entity service. It authenticates as the same shared
	// OAuth2 app as every other upstream; only its base URL and scopes are its
	// own. Unset keeps the entity-service path exactly as it was.
	// engineeringEntityClient is also read by GET /health/dependencies below,
	// nil the same way it's unset here when ENGINEERING_ENTITY_BASE_URL is unset.
	var engineeringEntityClient *entity.EngineeringEntityClient
	if engineeringBaseURL := strings.TrimSpace(os.Getenv("ENGINEERING_ENTITY_BASE_URL")); engineeringBaseURL != "" {
		engineeringBaseURL = mustHTTPSBaseURL("ENGINEERING_ENTITY_BASE_URL", engineeringBaseURL)
		engineeringEntityClient = entity.NewEngineeringEntityClient(entity.EngineeringEntityConfig{
			BaseURL:      engineeringBaseURL,
			TokenURL:     oauth2TokenURL,
			ClientID:     oauth2ClientID,
			ClientSecret: oauth2ClientSecret,
			Scopes:       splitComma(os.Getenv("ENGINEERING_ENTITY_SCOPES")),
		})
		caseHandler.WithEngineeringClient(engineeringEntityClient)
		slog.Info("GitHub issues are created through the engineering entity service")
	}
	// Optional: the container registry (robot-account) service, which backs the
	// read-only GET /projects/{id}/registry-tokens. It authenticates as the same
	// shared OAuth2 app as every other upstream; only its base URL and scopes are
	// its own. Unset leaves the route answering 503. Must be https.
	var registryClient *registry.Client
	if registryBaseURL := strings.TrimSpace(os.Getenv("REGISTRY_BASE_URL")); registryBaseURL != "" {
		registryBaseURL = mustHTTPSBaseURL("REGISTRY_BASE_URL", registryBaseURL)
		c, err := registry.NewClient(registry.Config{
			BaseURL:      registryBaseURL,
			TokenURL:     oauth2TokenURL,
			ClientID:     oauth2ClientID,
			ClientSecret: oauth2ClientSecret,
			Scopes:       splitComma(os.Getenv("REGISTRY_SCOPES")),
		})
		if err != nil {
			slog.Error("invalid environment variable", "key", "REGISTRY_BASE_URL", "err", err)
			os.Exit(1)
		}
		registryClient = c
	}
	// Optional: a Component Log Request starts the log collection pipeline.
	logCollectionCfg, logCollectionEnabled, err := loadLogCollectionConfig(os.Getenv)
	if err != nil {
		slog.Error("invalid log collection configuration", "err", err)
		os.Exit(1)
	}
	if logCollectionEnabled {
		caseHandler.WithLogCollection(customerEntityClient, logCollectionCfg)
		slog.Info("Component Log Requests start the log collection pipeline")
	}
	// Optional: base URL of the Salesforce org the webapp links account and
	// project ids to. Unset keeps salesforceUrl out of the responses; a
	// malformed value refuses to start.
	salesforceBaseURL, err := loadSalesforceBaseURL(os.Getenv("SALESFORCE_WEB_BASE_URL"))
	if err != nil {
		slog.Error("invalid environment variable", "key", "SALESFORCE_WEB_BASE_URL", "err", err)
		os.Exit(1)
	}
	accountHandler := handler.NewAccountHandler(customerEntityClient).WithSalesforceBaseURL(salesforceBaseURL)
	projectHandler := handler.NewProjectHandler(customerEntityClient).WithSalesforceBaseURL(salesforceBaseURL)
	// A nil *registry.Client must not become a non-nil interface: the handler
	// checks for nil to answer 503 when REGISTRY_BASE_URL is unset.
	var registrySearcher interface {
		SearchTokens(ctx context.Context, req registry.SearchPayload) ([]registry.Token, error)
	}
	if registryClient != nil {
		registrySearcher = registryClient
	}
	registryTokenHandler := handler.NewRegistryTokenHandler(customerEntityClient, registrySearcher)
	internalAccountHandler := handler.NewInternalAccountHandler(customerEntityClient)
	teamHandler := handler.NewTeamHandler(customerEntityClient)
	salesforceResyncHandler := handler.NewSalesforceResyncHandler(customerEntityClient)
	caseEscalationAccessHandler := handler.NewCaseEscalationAccessHandler(customerEntityClient)
	auditLogAdminHandler := handler.NewAuditLogAdminHandler(customerEntityClient)
	announcementExcludedProjectKeys := loadAnnouncementExcludedProjectKeys()
	announcementHandler := handler.NewAnnouncementHandler(customerEntityClient, announcementExcludedProjectKeys)
	announcementRequestHandler := handler.NewAnnouncementRequestHandler(customerEntityClient, announcementExcludedProjectKeys)
	announcementRegistryHandler := handler.NewAnnouncementRegistryHandler(customerEntityClient)
	productHandler := handler.NewProductHandler(customerEntityClient)
	deploymentHandler := handler.NewDeploymentHandler(customerEntityClient)
	kbArticleHandler := handler.NewKBArticleHandler(customerEntityClient)
	kbAdminHandler := handler.NewKBAdminHandler(customerEntityClient)
	changeRequestHandler := handler.NewChangeRequestHandler(customerEntityClient)
	itServiceHandler := handler.NewITServiceHandler(customerEntityClient)
	serviceOfferingHandler := handler.NewServiceOfferingHandler(customerEntityClient)
	groupHandler := handler.NewGroupHandler(customerEntityClient)
	mttrReportHandler := handler.NewMTTRReportHandler(customerEntityClient)
	referenceHandler := handler.NewReferenceHandler(dir).WithEntityClient(customerEntityClient)
	configurationItemHandler := handler.NewConfigurationItemHandler(customerEntityClient)
	catalogHandler := handler.NewCatalogHandler(customerEntityClient)
	timeCardHandler := handler.NewTimeCardHandler(customerEntityClient)
	productVulnerabilityHandler := handler.NewProductVulnerabilityHandler(customerEntityClient)
	conversationHandler := handler.NewConversationHandler(customerEntityClient)
	taskSlaHandler := handler.NewTaskSlaHandler(customerEntityClient)
	taskHandler := handler.NewTaskHandler(customerEntityClient)
	incidentHandler := handler.NewIncidentHandler(customerEntityClient)
	problemHandler := handler.NewProblemHandler(customerEntityClient)
	incidentTaskHandler := handler.NewIncidentTaskHandler(customerEntityClient)
	alertHandler := handler.NewAlertHandler(customerEntityClient)
	sreAlertHandler := handler.NewSreAlertHandler(customerEntityClient)
	outageHandler := handler.NewOutageHandler(customerEntityClient)
	alertMuteRuleHandler := handler.NewAlertMuteRuleHandler(customerEntityClient)
	// Muted alerts live in sre-alert-core-service's database, read through its "Alert Core Read API" with this
	// backend's shared OAuth2 app (subscribed to that API in Choreo); without a base URL the routes answer 503.
	var alertCoreClient *alertcore.Client
	if base := strings.TrimSpace(os.Getenv("ALERT_CORE_BASE_URL")); base != "" {
		// The access token must never travel over plain HTTP.
		base = mustHTTPSBaseURL("ALERT_CORE_BASE_URL", base)
		alertCoreClient = alertcore.NewClient(alertcore.Config{
			BaseURL:      base,
			TokenURL:     oauth2TokenURL,
			ClientID:     oauth2ClientID,
			ClientSecret: oauth2ClientSecret,
			Scopes:       splitComma(os.Getenv("ALERT_CORE_SCOPES")),
		})
	} else {
		slog.Warn("ALERT_CORE_BASE_URL not set; the muted-alerts and alert-field-values routes answer 503")
	}
	if strings.TrimSpace(os.Getenv("ALERT_CORE_API_TOKEN")) != "" {
		slog.Warn("ALERT_CORE_API_TOKEN is no longer used; alert-core is called with the shared OAuth2 app. Remove it")
	}
	// Pass an untyped nil rather than a nil *alertcore.Client, so the handler's nil check sees it.
	alertMuteRuleMutedAlertsHandler := handler.NewAlertMuteRuleMutedAlertsHandler(nil)
	if alertCoreClient != nil {
		alertMuteRuleMutedAlertsHandler = handler.NewAlertMuteRuleMutedAlertsHandler(alertCoreClient)
	}
	commentHandler := handler.NewCommentHandler(customerEntityClient)

	// Google Chat is not yet configured for every deployment, so its spaces
	// are read with os.Getenv (never mustEnv) — a missing or malformed value
	// only surfaces as an error the first time an alert is sent for a product
	// with no matching space.
	googleChatClient := notifications.NewGoogleChatClient(notifications.GoogleChatConfig{
		Spaces: parseGoogleChatSpaces(os.Getenv("NOTIFICATIONS_GOOGLE_CHAT_SPACES")),
	})
	notificationHandler := handler.NewNotificationHandler(googleChatClient, os.Getenv("CSM_PORTAL_WEB_BASE_URL"))

	// One guard authorises every route below (including /spl/*) and also
	// backs the permissions GET /users/me reports, so the two cannot drift
	// apart. Built before the SPL block below since its SPL handlers need
	// it too. accessCfg is also kept (not just the guard built from it) since
	// grantableRoles below needs the same AUTH_<ROLE>_ROLES lists directly.
	accessCfg := loadAccessConfig()
	// WithRoleIDs lets GetUser's withPortalRoles enrichment (see that file's
	// own doc comment) match a target user's held Asgardeo roles by ID
	// instead of by display name -- two distinct roles can share a name, but
	// never an ID. WithGroupNames is the same enrichment's second, independent
	// source: some portal roles are granted by Asgardeo GROUP membership
	// instead, configured directly by portal role key against the group's own
	// display name (ASGARDEO_ROLE_GROUP_NAMES, see
	// directory.ParseRoleGroupNames). Both are a no-op for RolesFor/GetMe's
	// own JWT-claim-based path, which is unaffected by either.
	accessGuard := handler.NewAccessGuard(accessCfg).WithRoleIDs(roleIDsByName).WithGroupNames(roleGroupNamesByKey)

	// Which portal roles CreateUser may grant via SCIM when an admin adds a
	// new user through the webapp, each already resolved to its real role ID
	// -- see handler.ResolveGrantableRoles's own doc comment. Empty when
	// ASGARDEO_ROLE_IDS configures none of AUTH_<ROLE>_ROLES' real role
	// names, in which case GET /roles/grantable reports none and CreateUser
	// rejects any grantRoles value as unknown.
	grantableRoles := handler.ResolveGrantableRoles(accessCfg, roleIDsByName)

	// Viewer-audience endpoints (ported from SupportPortalLite's Ballerina
	// backend) are always registered. Every one of them reads entity-service
	// through the shared customerEntityClient; only Google Drive (the /files
	// routes) is a separate upstream, independently optional: unset leaves
	// just its own endpoints failing at call time with a mapped upstream
	// error -- see loadViewerConfig.
	viewerCfg := loadViewerConfig()
	driveClient := googledrive.NewClient(googledrive.Config{
		ClientID:     viewerCfg.driveClientID,
		ClientSecret: viewerCfg.driveClientSecret,
		RefreshToken: viewerCfg.driveRefreshToken,
	})
	// Customer-health risk tracking used to be its own standalone MySQL
	// database (risk.NewClient opened and ping-checked a *sql.DB here);
	// that database has been migrated into entity-service's own Postgres
	// (migration 0219), so this is now just a thin wrapper over the
	// already-constructed, already-shared customerEntityClient -- no
	// connection of its own to open or fail.
	riskClient := risk.NewClient(customerEntityClient)

	// Accounts/projects/cases/team-members read/search/comment paths used
	// to have their own translation layer here for the viewer frontend. All
	// four merged onto CS Portal's own /accounts, /projects, /cases, and
	// /teams/{id}/members routes below instead, since the viewer audience
	// reads the exact same entity-service data those routes already serve.
	// What's constructed here is only what has no shared-route equivalent.
	postgresLookups := handler.NewPostgresLookupsClient(customerEntityClient)
	postgresReports := handler.NewPostgresReportsClient(customerEntityClient)
	postgresUsageMetrics := handler.NewPostgresUsageMetricsClient(customerEntityClient)

	viewerHandlers := &viewerHandlerSet{
		reports:        handler.NewReportsHandler(postgresReports, accessGuard),
		lookups:        handler.NewLookupsHandler(postgresLookups, accessGuard),
		usageMetrics:   handler.NewUsageMetricsHandler(postgresUsageMetrics, accessGuard),
		files:          handler.NewFilesHandler(driveClient, accessGuard),
		customerHealth: handler.NewCustomerHealthHandler(riskClient, handler.NewPostgresCustomerHealthClient(customerEntityClient), customerEntityClient, accessGuard),
		userInfo:       handler.NewUserInfoHandler(customerEntityClient, accessGuard),
		accountEsc:     handler.NewViewerAccountHandler(handler.NewPostgresViewerAccountClient(customerEntityClient), accessGuard),
	}
	slog.Info("viewer-access endpoints registered",
		"googleDriveConfigured", viewerCfg.driveClientID != "")

	updatesCfg := updates.Config{
		BaseURL:      mustEnv("UPDATES_BASE_URL"),
		TokenURL:     oauth2TokenURL,
		ClientID:     oauth2ClientID,
		ClientSecret: oauth2ClientSecret,
		Scopes:       splitComma(os.Getenv("UPDATES_SCOPES")),
	}
	updatesClient := updates.NewClient(updatesCfg)
	updatesHandler := handler.NewUpdatesHandler(updatesClient)

	scimCfg := scim.Config{
		BaseURL:      mustEnv("SCIM_BASE_URL"),
		TokenURL:     oauth2TokenURL,
		ClientID:     oauth2ClientID,
		ClientSecret: oauth2ClientSecret,
		Scopes:       splitComma(os.Getenv("SCIM_SCOPES")),
	}
	scimClient := scim.NewClient(scimCfg)
	internalAccountHandler.WithIdentityLookup(scimClient)

	// csm-notification-service and csm-integration-service are only used
	// today to back GET /health/dependencies below — this backend has no
	// other reason to call either directly (notifications and Event Hub
	// publishing both live in entity-service/csm-notification-service now,
	// see this file's own "Upstream service modules" note in CLAUDE.md).
	// Both base URLs are optional, same as ENGINEERING_ENTITY_BASE_URL above:
	// an environment that hasn't wired one yet just reports that dependency
	// as "not_configured" rather than failing startup.
	var notificationPinger handler.HealthPinger
	if v := strings.TrimSpace(os.Getenv("CSM_NOTIFICATION_SERVICE_BASE_URL")); v != "" {
		v = mustHTTPSBaseURL("CSM_NOTIFICATION_SERVICE_BASE_URL", v)
		notificationPinger = csmnotification.NewClient(csmnotification.Config{
			BaseURL:      v,
			TokenURL:     oauth2TokenURL,
			ClientID:     oauth2ClientID,
			ClientSecret: oauth2ClientSecret,
			Scopes:       splitComma(os.Getenv("CSM_NOTIFICATION_SERVICE_SCOPES")),
		})
	}
	var integrationPinger handler.HealthPinger
	if v := strings.TrimSpace(os.Getenv("CSM_INTEGRATION_SERVICE_BASE_URL")); v != "" {
		v = mustHTTPSBaseURL("CSM_INTEGRATION_SERVICE_BASE_URL", v)
		integrationPinger = csmintegration.NewClient(csmintegration.Config{
			BaseURL:      v,
			TokenURL:     oauth2TokenURL,
			ClientID:     oauth2ClientID,
			ClientSecret: oauth2ClientSecret,
			Scopes:       splitComma(os.Getenv("CSM_INTEGRATION_SERVICE_SCOPES")),
		})
	}
	// engineeringPinger is declared as the interface type directly (never a
	// *entity.EngineeringEntityClient variable passed straight through) so a
	// nil engineeringEntityClient yields a true nil interface here, not a
	// non-nil interface boxing a nil pointer — the same typed-nil pitfall
	// noted on notificationPinger/integrationPinger above.
	var engineeringPinger handler.HealthPinger
	if engineeringEntityClient != nil {
		engineeringPinger = engineeringEntityClient
	}
	// aiClient stays nil (and aiPinger an untyped nil) when the service is
	// not configured; see notificationPinger above for the typed-nil pitfall.
	var aiClient *csmai.Client
	var aiPinger handler.HealthPinger
	if aiCfg.Enabled() {
		aiClient = csmai.NewClient(csmai.Config{
			BaseURL:      aiCfg.BaseURL,
			TokenURL:     oauth2TokenURL,
			ClientID:     oauth2ClientID,
			ClientSecret: oauth2ClientSecret,
			Scopes:       aiCfg.Scopes,
			Timeout:      aiCfg.Timeout,
		})
		aiPinger = aiClient
	}
	healthHandler := handler.NewHealthHandler(scimClient, updatesClient, notificationPinger, integrationPinger, engineeringPinger).
		WithAIIntegration(aiPinger).
		WithEntityService(customerEntityClient)

	// timecardApproverRoleIDs is optional: empty means none of
	// AUTH_TIMECARD_APPROVER_ROLES' real role names has a configured ID, in
	// which case GetTimeCardApprovers itself returns 404 rather than the
	// route going unregistered -- see its own route registration below for
	// why. More than one ID is possible: AUTH_TIMECARD_APPROVER_ROLES can name
	// several real role names, each with its own configured ID, and an
	// approver holding any one of them must be listed. Derived from
	// grantableRoles (the same resolution CreateUser's own grant uses) rather
	// than a second, parallel lookup.
	timecardApproverRoleIDs := handler.RoleIDsForKey(grantableRoles, "timecard_approver")
	// Approvers are emailed when a banner or announcement is sent for approval:
	// the members of the approver role(s), read from SCIM like the time card
	// approvers. With no role ID configured nobody is emailed, and approving
	// still works from the role/admin check.
	approverRoleIDs := handler.RoleIDsForKey(grantableRoles, "approver")
	if len(approverRoleIDs) == 0 {
		slog.Warn("no approver role ID is configured (AUTH_APPROVER_ROLES with an ASGARDEO_ROLE_IDS entry): approval requests will be created but nobody will be emailed")
	}
	approverEmails := handler.NewApproverEmailResolver(scimClient, approverRoleIDs)
	announcementRequestHandler.WithApproverEmails(approverEmails)
	usersHandler := handler.NewUsersHandler(scimClient, customerEntityClient, dir, timecardApproverRoleIDs).
		WithAccessGuard(accessGuard).
		WithGrantableRoles(grantableRoles).
		WithGitInternals(gitInternalsOn).
		WithSalesforceBaseURL(salesforceBaseURL)
	grantableRolesHandler := handler.NewGrantableRolesHandler(grantableRoles)
	dashboardHandler := handler.NewDashboardHandler(accessGuard)
	// The AI integration service makes the model calls when configured
	// (CSM_AI_INTEGRATION_SERVICE_BASE_URL); without it, the generate page
	// answers with a fixed sample. This backend holds no model client.
	dashboardGenerator := handler.NewSampleDashboardGenerator()
	// PLG reaches entity-service as csm-portal does (see plg.Mount below).
	plgEntityDefaults := plgconfig.EntityDefaults{
		BaseURL:      customerEntityCfg.BaseURL,
		TokenURL:     oauth2TokenURL,
		ClientID:     oauth2ClientID,
		ClientSecret: oauth2ClientSecret,
		Scope:        os.Getenv("CUSTOMER_ENTITY_SCOPES"),
	}
	if aiClient != nil {
		dashboardGenerator = handler.NewServiceDashboardGenerator(aiClient, dir.TeamResults())
		// The PLG playbooks' answer fields go with every generate request,
		// read with PLG's own entity-service configuration (see plg.Mount).
		playbooks, err := plg.NewPlaybookLister(os.Getenv("PLG_CONFIG_FILE"), plgEntityDefaults)
		if err != nil {
			slog.Error("failed to configure the PLG playbook list", "err", err)
			os.Exit(1)
		}
		dashboardGenerator = handler.WithPlaybooks(dashboardGenerator, playbooks)
	}
	slog.Info("dashboard generation", "aiIntegrationService", aiClient != nil, "timeout", aiCfg.Timeout)
	// A team named in a generated dashboard's creTeam / sreTeam filter (its
	// registry key) becomes the team's group id, once, here.
	dashboardGenerator = handler.WithDashboardTeams(dashboardGenerator, dir.TeamResults())
	// A product named in a generated dashboard's product filter ("API
	// Manager") becomes the product's own name ("WSO2 API Manager"), once,
	// here: the case search matches product names exactly.
	dashboardGenerator = handler.WithDashboardProducts(dashboardGenerator, customerEntityClient)
	// A project named in a generated dashboard's project filter (its key or
	// name) becomes a projectId filter on the project's id, once, here: the
	// case search filters projects by id.
	dashboardGenerator = handler.WithDashboardProjects(dashboardGenerator, customerEntityClient)
	// Likewise an account (a customer's name or account number) becomes an
	// accountId filter on the account's id.
	dashboardGenerator = handler.WithDashboardAccounts(dashboardGenerator, customerEntityClient)
	// A region filter's values are checked against the regions of the
	// cases' accounts, and written as an account writes them.
	dashboardGenerator = handler.WithDashboardRegions(dashboardGenerator, customerEntityClient)
	dashboardGenerateHandler := handler.NewDashboardGenerateHandler(dashboardGenerator).
		WithRateLimit(handler.NewGenerateRateLimiter(generateLimits.PerMinute, generateLimits.PerDay))
	customDashboardHandler := handler.NewCustomDashboardHandler(customerEntityClient).WithTeams(dir.TeamResults())
	caseHandler = caseHandler.WithAccessGuard(accessGuard)
	projectHandler = projectHandler.WithAccessGuard(accessGuard)
	timeCardHandler = timeCardHandler.WithAccessGuard(accessGuard)
	incidentHandler = incidentHandler.WithAccessGuard(accessGuard).
		WithRestrictedProductTeamProjectTypes(loadProductTeamRestrictedProjectTypes())
	changeRequestHandler = changeRequestHandler.WithAccessGuard(accessGuard)
	commentHandler = commentHandler.WithAccessGuard(accessGuard)
	teamHandler = teamHandler.WithAccessGuard(accessGuard)

	authCfg := middleware.Config{
		JWKSEndpoint:          mustEnv("AUTH_JWKS_ENDPOINT"),
		Issuer:                mustEnv("AUTH_ISSUER"),
		Audiences:             splitComma(mustEnv("AUTH_AUDIENCE")),
		ClockSkew:             5 * time.Second,
		TokenValidatorEnabled: os.Getenv("AUTH_TOKEN_VALIDATOR_ENABLED") != "false",
	}

	// Every route goes through route(), which takes the permission it needs as
	// a required argument: there is no default, so a new route cannot be
	// registered without someone deciding who may call it. /health and
	// /health/dependencies are the two exceptions and are exempt in the Auth
	// middleware too.
	mux := http.NewServeMux()
	route := func(pattern string, perm handler.Permission, h http.HandlerFunc) {
		mux.HandleFunc(pattern, accessGuard.Require(perm, h))
	}
	// routeAll registers a route that needs EVERY listed permission rather than
	// any one role satisfying a single one -- see AccessGuard.RequireAll and
	// PermCreateAnnouncement, the only user today.
	routeAll := func(pattern string, h http.HandlerFunc, perms ...handler.Permission) {
		mux.HandleFunc(pattern, accessGuard.RequireAll(h, perms...))
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	// GET /health/dependencies is a second, exempt-from-auth probe alongside
	// GET /health above, not a route requiring a permission — see
	// HealthHandler's own doc comment for why the two are kept separate.
	mux.HandleFunc("GET /health/dependencies", healthHandler.GetHealthDependencies)
	route("POST /cases", handler.PermWrite, caseHandler.CreateCase)
	route("GET /cases/{id}", handler.PermViewSharedEntity, caseHandler.GetCase)
	route("PATCH /cases/{id}", handler.PermWrite, caseHandler.PatchCase)
	// PermCreateWorkNote, not PermWrite -- the route-level floor is
	// deliberately broader (includes worknote_creator) since a work_note is
	// a narrower action than every other write this handler's siblings
	// guard; CreateCaseComment itself requires full PermWrite for any
	// comment that isn't a work_note -- see PermCreateWorkNote's own doc
	// comment.
	route("POST /cases/{id}/comments", handler.PermCreateWorkNote, caseHandler.CreateCaseComment)
	route("POST /cases/{id}/request-update", handler.PermWrite, caseHandler.RequestCaseUpdate)
	route("GET /case-update-request-templates", handler.PermView, caseHandler.GetCaseUpdateRequestTemplates)
	route("POST /cases/{id}/comments/search", handler.PermViewSharedEntity, caseHandler.SearchCaseComments)
	// Generic comment edit/delete — applies to a comment by id regardless of
	// which aggregate (case, change request, incident, ...) it was created
	// under. Gated by PermUpdateDeleteComment, not plain PermWrite (see that
	// permission's own doc comment in access.go): comment_updater, cs_engineer
	// and admin all reach the handler; entity-service's own author-or-admin
	// check still decides which specific comment they may actually touch.
	route("PATCH /comments/{id}", handler.PermUpdateDeleteComment, commentHandler.UpdateComment)
	route("DELETE /comments/{id}", handler.PermUpdateDeleteComment, commentHandler.DeleteComment)
	route("POST /cases/{id}/activities/search", handler.PermView, caseHandler.SearchCaseActivities)
	route("GET /cases/{id}/escalations", handler.PermView, caseHandler.GetCaseEscalations)
	// PermView, not PermEscalate: somebody an admin named as allowed to
	// de-escalate needs no escalation role. The handler checks PermEscalate
	// itself for escalating and for a team lead's de-escalation.
	route("POST /cases/{id}/escalations", handler.PermView, caseHandler.CreateCaseEscalation)
	route("POST /attachments/search", handler.PermView, caseHandler.SearchCaseAttachments)
	// Stored attachments, forwarded to the entity service, which owns every
	// access decision and holds the files in Azure Blob Storage. This backend holds
	// no storage credential: it forwards an upload's chunks and streams a download
	// or a comment's inline image back (so those are PermDownloadAttachment);
	// upload, confirm and delete are PermWrite.
	storedAttachmentHandler := handler.NewStoredAttachmentHandler(customerEntityClient).
		WithAccessGuard(accessGuard).
		WithRestrictedProductTeamProjectTypes(loadProductTeamRestrictedProjectTypes())
	blobAttachmentHandler := handler.NewBlobAttachmentHandler(customerEntityClient).WithAccessGuard(accessGuard)
	route("POST /attachments/upload", handler.PermUploadAttachment, storedAttachmentHandler.InitiateUpload)
	route("PUT /attachments/upload/{id}/chunks/{index}", handler.PermUploadAttachment, blobAttachmentHandler.PutChunk)
	route("GET /attachments/upload/{id}/chunks", handler.PermUploadAttachment, blobAttachmentHandler.ListChunks)
	route("POST /attachments/upload/{id}/confirm", handler.PermUploadAttachment, blobAttachmentHandler.ConfirmUpload)
	route("POST /attachments/delete", handler.PermWrite, blobAttachmentHandler.DeleteAttachment)
	route("GET /attachments/limits", handler.PermView, blobAttachmentHandler.Limits)
	route("POST /attachments/{id}/upload-links", handler.PermUploadAttachment, blobAttachmentHandler.DirectUploadLinks)
	route("GET /attachments/download/{id}/content", handler.PermDownloadAttachment, blobAttachmentHandler.Download)
	route("POST /attachments/{id}/download-links", handler.PermDownloadAttachment, blobAttachmentHandler.DirectDownloadLink)
	route("GET /attachments/inline/{id}/content", handler.PermDownloadAttachment, blobAttachmentHandler.InlineImage)
	route("POST /cases/{id}/call-requests", handler.PermWrite, caseHandler.CreateCallRequest)
	route("POST /cases/{id}/call-requests/search", handler.PermView, caseHandler.SearchCallRequests)
	route("POST /call-requests/search", handler.PermView, caseHandler.SearchAllCallRequests)
	route("PATCH /cases/{caseId}/call-requests/{callRequestId}", handler.PermWrite, caseHandler.PatchCallRequest)
	route("POST /cases/{id}/github-issues", handler.PermWrite, caseHandler.CreateCaseGithubIssue)
	// Product work items (git internals): registered only with
	// GIT_INTERNALS_ENABLED=true, so with it off these paths 404 like any unknown
	// one. The entity service re-checks that the caller is internal.
	if gitInternalsOn {
		productWorkItemHandler := handler.NewProductWorkItemHandler(customerEntityClient).WithAccessGuard(accessGuard)
		route("GET /cases/{id}/product-work-items", handler.PermView, productWorkItemHandler.ListCaseProductWorkItems)
		route("POST /cases/{id}/product-work-items/links", handler.PermWrite, productWorkItemHandler.LinkCaseProductWorkItem)
		route("DELETE /cases/{id}/product-work-items/{workItemId}/link", handler.PermWrite, productWorkItemHandler.UnlinkCaseProductWorkItem)
		route("GET /product-work-items/{id}", handler.PermView, productWorkItemHandler.GetProductWorkItem)
		route("GET /product-work-items/{id}/content", handler.PermView, productWorkItemHandler.GetProductWorkItemContent)
		route("GET /product-work-items/{id}/github-assets", handler.PermDownloadAttachment, productWorkItemHandler.GetProductWorkItemGitHubAsset)
		route("POST /product-work-items/search", handler.PermView, productWorkItemHandler.SearchProductWorkItems)
		route("GET /product-work-items/dashboard", handler.PermViewProductDiscussionDashboard, productWorkItemHandler.GetProductDiscussionDashboard)
		route("POST /product-work-items/{id}/comments", handler.PermWrite, productWorkItemHandler.CommentProductWorkItem)
		route("POST /product-work-items/{id}/board-status", handler.PermWrite, productWorkItemHandler.SetProductWorkItemBoardStatus)
		route("POST /product-work-items/{id}/close", handler.PermWrite, productWorkItemHandler.CloseProductWorkItem)
		route("POST /product-work-items/{id}/commands/{commandId}/retry", handler.PermWrite, productWorkItemHandler.RetryProductWorkItemCommand)
	}
	route("POST /cases/{id}/tags", handler.PermWrite, caseHandler.AddCaseTag)
	route("DELETE /cases/{id}/tags/{tagId}", handler.PermWrite, caseHandler.RemoveCaseTag)
	route("POST /tags/search", handler.PermView, caseHandler.SearchTags)
	// Deprecated: the query-parameter form of tag search, kept for one release
	// so this service and its callers can be deployed independently. Remove it
	// (and CaseHandler.SearchTagsQuery) once every caller is on the POST.
	//nolint:staticcheck // SA1019: intentional one-release compatibility route; remove with the handler.
	route("GET /tags/search", handler.PermView, caseHandler.SearchTagsQuery)
	route("POST /cases/search", handler.PermViewSharedEntity, caseHandler.SearchCases)
	route("POST /cases/aggregate", handler.PermView, caseHandler.AggregateCases)
	route("POST /cases/volume-trend", handler.PermView, caseHandler.VolumeTrend)
	route("POST /cases/feedback/search", handler.PermView, caseHandler.SearchFeedback)
	route("POST /cases/feedback/aggregate", handler.PermView, caseHandler.AggregateFeedback)
	route("GET /dashboards", handler.PermView, dashboardHandler.GetDashboards)
	// Registered before the {dashboardId} wildcard purely for readability —
	// net/http's ServeMux resolves by specificity, not registration order,
	// so these literal paths win over the wildcard regardless.
	route("GET /dashboards/filter-presets", handler.PermView, dashboardHandler.GetFilterPresets)
	route("GET /dashboards/sections", handler.PermView, dashboardHandler.GetSharedSections)
	route("GET /dashboards/{dashboardId}", handler.PermView, dashboardHandler.GetDashboardDetail)
	// Custom Dashboards' generate page. PermWrite (cs_engineer, admin) matches
	// the webapp's `canWrite` on that menu section. A literal path, so it never
	// collides with the {dashboardId} wildcard, which is GET only anyway.
	// A generated dashboard may hold PLG widgets; every PermWrite role also
	// holds PermUsePlg (TestAccessGuard_DashboardWritersCanReadPlg).
	route("POST /dashboards/generate", handler.PermWrite, dashboardGenerateHandler.GenerateDashboard)
	// My Dashboards: the caller's own saved dashboards, stored in entity-service.
	// Same permission as generating one. "custom" is a literal segment, so it
	// never collides with the {dashboardId} wildcard.
	route("GET /dashboards/custom", handler.PermWrite, customDashboardHandler.ListCustomDashboards)
	route("GET /dashboards/custom/{id}", handler.PermWrite, customDashboardHandler.GetCustomDashboard)
	route("PUT /dashboards/custom/{id}", handler.PermWrite, customDashboardHandler.SaveCustomDashboard)
	route("DELETE /dashboards/custom/{id}", handler.PermWrite, customDashboardHandler.DeleteCustomDashboard)
	// Sharing one of the caller's dashboards, view only (owner only).
	route("GET /dashboards/custom/{id}/shares", handler.PermWrite, customDashboardHandler.ListCustomDashboardShares)
	route("PUT /dashboards/custom/{id}/shares/{userId}", handler.PermWrite, customDashboardHandler.AddCustomDashboardShare)
	route("DELETE /dashboards/custom/{id}/shares/{userId}", handler.PermWrite, customDashboardHandler.RemoveCustomDashboardShare)
	// Sharing a saved dashboard with a registry team (by team key); whoever
	// is in the team sees it under Shared Dashboards.
	route("GET /dashboards/custom/{id}/team-shares", handler.PermWrite, customDashboardHandler.ListCustomDashboardTeamShares)
	route("PUT /dashboards/custom/{id}/team-shares/{teamKey}", handler.PermWrite, customDashboardHandler.AddCustomDashboardTeamShare)
	route("DELETE /dashboards/custom/{id}/team-shares/{teamKey}", handler.PermWrite, customDashboardHandler.RemoveCustomDashboardTeamShare)
	// Sharing a saved dashboard by link (owner only): anyone internal who
	// opens the link sees it under Shared Dashboards while it stays on.
	route("GET /dashboards/custom/{id}/link", handler.PermWrite, customDashboardHandler.GetCustomDashboardLink)
	route("PUT /dashboards/custom/{id}/link", handler.PermWrite, customDashboardHandler.EnableCustomDashboardLink)
	route("DELETE /dashboards/custom/{id}/link", handler.PermWrite, customDashboardHandler.DisableCustomDashboardLink)
	// Dashboards other users shared with the caller, view only. "shared" is a
	// literal segment, like "custom", so it never collides with {dashboardId}.
	// PermView, like the system dashboards: anyone a dashboard can be shared
	// with (any internal user, any member of a team) can open it, and its
	// widgets query with the viewer's own permissions.
	route("GET /dashboards/shared", handler.PermView, customDashboardHandler.ListSharedDashboards)
	route("GET /dashboards/shared/{id}", handler.PermView, customDashboardHandler.GetSharedDashboard)
	// Opening a link is PermView like reading a share: anyone a link can
	// reach (any internal user) can open it. The link id is in the body.
	route("POST /dashboards/shared/link", handler.PermView, customDashboardHandler.OpenDashboardLink)
	route("GET /updates/product-update-levels", handler.PermViewUpdates, updatesHandler.GetProductUpdateLevels)
	route("POST /updates/levels/search", handler.PermViewUpdates, updatesHandler.SearchUpdatesBetweenUpdateLevels)
	route("GET /users/me", handler.PermAuthenticated, usersHandler.GetMe)
	route("PATCH /users/me", handler.PermAuthenticated, usersHandler.PatchMe)
	route("GET /users/me/saved-filter-views", handler.PermAuthenticated, usersHandler.ListSavedFilterViews)
	route("PATCH /users/me/saved-filter-views", handler.PermAuthenticated, usersHandler.SaveSavedFilterView)
	route("DELETE /users/me/saved-filter-views", handler.PermAuthenticated, usersHandler.DeleteSavedFilterView)
	route("POST /users/me/saved-filter-views/reorder", handler.PermAuthenticated, usersHandler.ReorderSavedFilterView)
	route("POST /users/search", handler.PermView, usersHandler.SearchUsers)
	// Batch id-to-name lookup for the KB article lists (author and
	// reviewer columns). Not /users/search with an id filter: that filter
	// is ServiceNow-only and 400s against Postgres.
	route("POST /users/by-ids", handler.PermView, usersHandler.GetUsersByIDs)
	route("GET /users/{id}", handler.PermView, usersHandler.GetUser)
	route("POST /users", handler.PermAdmin, usersHandler.CreateUser)
	// cs_engineer or admin (PermWrite is held by exactly those two roles):
	// lets one of them update someone else's profile (timezone and/or
	// phone) -- needed when reassigning a team lead who has no phone on
	// file yet (see the /teams/{id}/lead comment above).
	route("PATCH /users/{id}", handler.PermWrite, usersHandler.UpdateUser)
	// Admin-only, like POST /users' own grantRoles field (the same
	// grantableRoles resolution and the same GET /roles/grantable vocabulary)
	// -- grants and revokes portal permission roles on a user who already
	// exists (the portal's role checkboxes), instead of only at the moment a
	// new one is created.
	route("PATCH /users/{id}/roles", handler.PermAdmin, usersHandler.PatchUserRoles)
	// Registered unconditionally, even when timecardApproverRoleIDs is empty:
	// GetTimeCardApprovers itself returns 404 when disabled. Registering it
	// only when configured would instead let the request fall through to the
	// wildcard GET /users/{id} above, which rejects the literal path segment
	// "time-card-approvers" as an invalid UUID with 400, not a clean 404.
	route("GET /users/time-card-approvers", handler.PermView, usersHandler.GetTimeCardApprovers)
	route("POST /roles/search", handler.PermView, referenceHandler.SearchRoles)
	// Admin-only: the portal roles an admin may grant a new user via POST
	// /users' own grantRoles field -- the Add User dialog's only caller.
	route("GET /roles/grantable", handler.PermAdmin, grantableRolesHandler.GetGrantableRoles)
	route("POST /teams/search", handler.PermView, referenceHandler.SearchTeams)
	route("GET /teams/{id}/members", handler.PermViewSharedEntity, teamHandler.GetTeamMembers)
	// The route-level floor is the same as GetTeamMembers; the handler itself
	// narrows further to an Asgardeo admin or this specific team's own lead
	// (TeamHandler.authorizeChatWebhookActor) -- a Chat webhook URL is a
	// bearer credential once set, so "any staff member who can view a team's
	// roster" is deliberately not enough here. A single generic team
	// resource (mirroring GET/PATCH /users/{id}) rather than a dedicated
	// /teams/{id}/chat-webhook route.
	route("GET /teams/{id}", handler.PermViewSharedEntity, teamHandler.GetTeam)
	route("PATCH /teams/{id}", handler.PermViewSharedEntity, teamHandler.UpdateTeam)
	// Admin-only: reassigning a team's lead also reassigns who entity-service's
	// incident call-escalation ladder pages for this team -- see that repo's
	// own CLAUDE.md.
	route("POST /teams/{id}/lead", handler.PermAdmin, teamHandler.AssignLead)
	// Admin-only: who may de-escalate any case besides the leads of the case's
	// own ABT team (Admin > Escalation access). entity-service checks the
	// caller's admin role again from their token.
	route("GET /case-escalation-access/deescalators", handler.PermAdmin, caseEscalationAccessHandler.ListDeescalators)
	route("PUT /case-escalation-access/deescalators/{userId}", handler.PermAdmin, caseEscalationAccessHandler.PutDeescalator)
	route("DELETE /case-escalation-access/deescalators/{userId}", handler.PermAdmin, caseEscalationAccessHandler.DeleteDeescalator)
	// Admin-only: the audit log screen (Admin > Audit log): search the log, see which
	// tables are audited, and ask for a change to that (another admin approves it). entity-service accepts only this
	// backend's client id acting for the signed-in person.
	route("POST /audit-log/search", handler.PermAdmin, auditLogAdminHandler.Search)
	route("GET /audit-log/tables", handler.PermAdmin, auditLogAdminHandler.ListTables)
	route("GET /audit-log/tables/{table}/columns", handler.PermAdmin, auditLogAdminHandler.ListColumns)
	// What is audited changes only through a request that a second admin approves.
	route("POST /audit-log/requests", handler.PermAdmin, auditLogAdminHandler.CreateRequest)
	route("GET /audit-log/requests", handler.PermAdmin, auditLogAdminHandler.ListRequests)
	route("POST /audit-log/requests/{id}/approve", handler.PermAdmin, auditLogAdminHandler.Approve)
	route("POST /audit-log/requests/{id}/reject", handler.PermAdmin, auditLogAdminHandler.Reject)
	route("POST /audit-log/requests/{id}/cancel", handler.PermAdmin, auditLogAdminHandler.Cancel)
	route("GET /accounts/{id}", handler.PermViewSharedEntity, accountHandler.GetAccount)
	// Admin-only: CRE/SRE team is a temporary override of ServiceNow's own
	// value (see AccountService.UpdateAccountTeams's doc comment) — no other
	// staff role should be able to set it. The same route carries the account's
	// AI tool setting (isAiUseEnabled), also admin-only here; entity-service
	// admits that field only from this backend.
	route("PATCH /accounts/{id}", handler.PermAdmin, accountHandler.UpdateAccountTeams)
	// Admin-only: compare one account's or project's Salesforce data with the
	// database, then overwrite the chosen components. Synchronous and slow
	// (up to about a minute); entity-service re-checks admin and serialises
	// per target.
	route("POST /salesforce/resync/preview", handler.PermAdmin, salesforceResyncHandler.Preview)
	route("POST /salesforce/resync/apply", handler.PermAdmin, salesforceResyncHandler.Apply)
	// Accounts and projects with no Salesforce record, and who may join them.
	route("POST /accounts", handler.PermAdmin, internalAccountHandler.CreateAccount)
	route("POST /accounts/{id}/projects", handler.PermAdmin, internalAccountHandler.CreateAccountProject)
	route("POST /projects/{id}/contacts", handler.PermAdmin, internalAccountHandler.InviteProjectContact)
	route("POST /projects/{id}/contacts/remove", handler.PermAdmin, internalAccountHandler.RemoveProjectContact)
	route("POST /projects/{id}/contacts/roles", handler.PermAdmin, internalAccountHandler.UpdateProjectContactRoles)
	route("POST /accounts/search", handler.PermViewSharedEntity, accountHandler.SearchAccounts)
	route("POST /accounts/{id}/contacts/search", handler.PermView, accountHandler.SearchAccountContacts)
	route("GET /projects/{id}", handler.PermViewSharedEntity, projectHandler.GetProject)
	route("GET /projects/{id}/metadata", handler.PermView, projectHandler.GetProjectMetadata)
	// Read-only list of a project's registry tokens, for staff who cannot hold
	// the project's admin contact role. PermView, the same floor as the project
	// metadata and onboarding-status reads; nothing here creates or revokes one.
	route("GET /projects/{id}/registry-tokens", handler.PermView, registryTokenHandler.GetProjectRegistryTokens)
	route("POST /projects/search", handler.PermViewSharedEntity, projectHandler.SearchProjects)
	route("POST /projects/aggregate", handler.PermViewSharedEntity, projectHandler.AggregateProjects)
	route("POST /announcements/audience/search", handler.PermView, announcementHandler.SearchCustomerAnnouncementAudience)
	route("GET /announcements/audience/excluded-project-keys", handler.PermView, announcementHandler.GetExcludedProjectKeys)
	routeAll("POST /announcement-requests", announcementRequestHandler.CreateAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	route("GET /announcement-requests/{id}", handler.PermView, announcementRequestHandler.GetAnnouncementRequest)
	// The request list (drafts and requests awaiting approval) is the creators'
	// workspace, so unlike the single-request reads below it needs both
	// PermWrite and PermCreateAnnouncement. GET /announcement-requests/{id} and
	// its updates/deliveries stay PermView: a published announcement in the main
	// list opens the same request dialog for its "delivered to" summary.
	routeAll("POST /announcement-requests/search", announcementRequestHandler.SearchAnnouncementRequests, handler.PermWrite, handler.PermCreateAnnouncement)
	route("POST /announcements/registry/search", handler.PermView, announcementRegistryHandler.SearchAnnouncementRegistry)
	routeAll("PATCH /announcement-requests/{id}", announcementRequestHandler.UpdateAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/dry-run", announcementRequestHandler.RecordAnnouncementRequestDryRun, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/submit", announcementRequestHandler.SubmitAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	// Approve is the approval decision itself: approver or admin (PermApproveRequest),
	// and entity-service refuses the creator approving their own request. Every
	// other write on this workflow needs BOTH PermWrite and PermCreateAnnouncement
	// (announcement_creator or admin).
	route("POST /announcement-requests/{id}/approve", handler.PermApproveRequest, announcementRequestHandler.ApproveAnnouncementRequest)
	routeAll("POST /announcement-requests/{id}/schedule", announcementRequestHandler.ScheduleAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/publish", announcementRequestHandler.PublishAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/updates", announcementRequestHandler.CreateAnnouncementRequestUpdate, handler.PermWrite, handler.PermCreateAnnouncement)
	route("GET /announcement-requests/{id}/updates", handler.PermView, announcementRequestHandler.ListAnnouncementRequestUpdates)
	routeAll("POST /announcement-requests/{id}/deliveries", announcementRequestHandler.RecordAnnouncementRequestDeliveries, handler.PermWrite, handler.PermCreateAnnouncement)
	route("GET /announcement-requests/{id}/deliveries", handler.PermView, announcementRequestHandler.ListAnnouncementRequestDeliveries)
	route("POST /projects/{id}/contacts/search", handler.PermViewSharedEntity, projectHandler.SearchProjectContacts)
	route("GET /projects/{id}/contacts/{contactId}", handler.PermView, projectHandler.GetProjectContact)
	// Customer-onboarding status per project contact — off by default (see
	// loadOnboardingStatusEnabled). When off the handler is not constructed
	// and the route is not registered, so the path 404s like any unknown one
	// and nothing else in this backend changes.
	if loadOnboardingStatusEnabled() {
		onboardingStepHandler := handler.NewOnboardingStepHandler(customerEntityClient)
		route("GET /projects/{id}/onboarding-steps", handler.PermView, onboardingStepHandler.GetProjectOnboardingSteps)
	}
	// PermUpdateProject, not PermWrite -- the route floor is deliberately
	// broader (includes onboarding_lead); UpdateProject itself requires
	// PermManageOnboarding for the onboarding fields and PermWrite for every
	// other field.
	route("PATCH /projects/{id}", handler.PermUpdateProject, projectHandler.UpdateProject)
	route("POST /products/search", handler.PermView, productHandler.SearchProducts)
	route("GET /products/github-repo", handler.PermView, productHandler.GetProductRepoMapping)
	route("POST /products/{id}/versions/search", handler.PermView, productHandler.SearchProductVersions)
	// Product catalogue (the data behind the public Support Matrix and Release
	// Matrix), served by entity-service's products API under the same paths:
	// reads are PermView; writes (applied at once) are PermManageProductCatalog,
	// checked here only (entity-service does not check the role again).
	productCatalogHandler := handler.NewProductCatalogHandler(customerEntityClient)
	route("GET /products/{id}", handler.PermView, productCatalogHandler.GetProduct)
	route("POST /products", handler.PermManageProductCatalog, productCatalogHandler.CreateProduct)
	route("PATCH /products/{id}", handler.PermManageProductCatalog, productCatalogHandler.UpdateProduct)
	route("POST /products/{id}/versions", handler.PermManageProductCatalog, productCatalogHandler.CreateProductVersions)
	route("POST /product-versions/search", handler.PermView, productCatalogHandler.SearchAllProductVersions)
	route("GET /product-versions/{id}", handler.PermView, productCatalogHandler.GetProductVersion)
	route("PATCH /product-versions/{id}", handler.PermManageProductCatalog, productCatalogHandler.UpdateProductVersion)
	route("POST /product-versions/{id}/retire", handler.PermManageProductCatalog, productCatalogHandler.RetireProductVersion)
	route("GET /release-lines", handler.PermView, productCatalogHandler.ListReleaseLines)
	route("POST /release-lines", handler.PermManageProductCatalog, productCatalogHandler.CreateReleaseLine)
	route("PATCH /release-lines/{id}", handler.PermManageProductCatalog, productCatalogHandler.UpdateReleaseLine)
	route("POST /release-lines/{id}/retire", handler.PermManageProductCatalog, productCatalogHandler.RetireReleaseLine)
	route("GET /carbon-platform-history", handler.PermView, productCatalogHandler.ListCarbonPlatformHistory)
	route("GET /carbon-kernel-releases", handler.PermView, productCatalogHandler.ListCarbonKernelReleases)
	route("POST /deployments", handler.PermWrite, deploymentHandler.PostDeployment)
	route("POST /kb-articles", handler.PermWrite, kbArticleHandler.CreateKBArticle)
	route("GET /kb-articles/{id}", handler.PermView, kbArticleHandler.GetKBArticle)
	route("POST /kb-articles/search", handler.PermView, kbArticleHandler.SearchKBArticles)
	route("PATCH /kb-articles/{id}/state", handler.PermWrite, kbArticleHandler.PatchKBArticleState)
	route("PATCH /kb-articles/{id}", handler.PermWrite, kbArticleHandler.PatchKBArticleContent)
	route("GET /knowledge-bases", handler.PermView, kbArticleHandler.ListKnowledgeBases)
	route("POST /knowledge-bases", handler.PermAdmin, kbAdminHandler.CreateKnowledgeBase)
	route("PATCH /knowledge-bases/{id}", handler.PermAdmin, kbAdminHandler.UpdateKnowledgeBaseName)
	route("PATCH /knowledge-bases/{id}/active", handler.PermAdmin, kbAdminHandler.SetKnowledgeBaseActive)
	route("POST /kb-manager-users/search", handler.PermAdmin, kbAdminHandler.SearchKBManagerUsers)
	route("POST /kb-manager-users", handler.PermAdmin, kbAdminHandler.CreateKBManagerUser)
	route("DELETE /kb-manager-users", handler.PermAdmin, kbAdminHandler.DeleteKBManagerUser)
	route("POST /kb-manager-groups/search", handler.PermAdmin, kbAdminHandler.SearchKBManagerGroups)
	route("POST /kb-manager-groups", handler.PermAdmin, kbAdminHandler.CreateKBManagerGroup)
	route("DELETE /kb-manager-groups", handler.PermAdmin, kbAdminHandler.DeleteKBManagerGroup)
	route("GET /kb-managers/my-knowledge-bases", handler.PermView, kbArticleHandler.ListMyManagedKnowledgeBases)
	route("DELETE /kb-articles/{id}", handler.PermWrite, kbArticleHandler.DeleteKBArticle)
	route("GET /kb-articles/{id}/history", handler.PermView, kbArticleHandler.ListKBArticleHistory)
	route("POST /deployments/search", handler.PermView, deploymentHandler.SearchDeployments)
	route("PATCH /deployments/{id}", handler.PermWrite, deploymentHandler.PatchDeployment)
	route("PUT /deployments/{id}/air-gapped", handler.PermWrite, deploymentHandler.SetDeploymentAirGapped)
	route("POST /deployments/{id}/products", handler.PermWrite, deploymentHandler.PostDeployedProduct)
	route("POST /deployments/{id}/products/search", handler.PermView, deploymentHandler.SearchDeployedProducts)
	route("PATCH /deployments/{deploymentId}/products/{productId}", handler.PermWrite, deploymentHandler.PatchDeployedProduct)
	route("POST /deployed-products/projects/search", handler.PermView, deploymentHandler.SearchProjectsByProductVersion)
	route("POST /change-requests", handler.PermWrite, changeRequestHandler.CreateChangeRequest)
	route("GET /change-requests/{id}", handler.PermViewOperations, changeRequestHandler.GetChangeRequest)
	route("GET /change-requests/{id}/approvals", handler.PermViewOperations, changeRequestHandler.GetChangeRequestApprovals)
	route("POST /change-requests/{id}/approvals/decision", handler.PermWrite, changeRequestHandler.DecideChangeRequestApproval)
	route("PATCH /change-requests/{id}", handler.PermWrite, changeRequestHandler.PatchChangeRequest)
	route("POST /change-requests/search", handler.PermViewOperations, changeRequestHandler.SearchChangeRequests)
	route("POST /change-requests/aggregate", handler.PermViewOperations, changeRequestHandler.AggregateChangeRequests)
	route("POST /change-requests/link-options", handler.PermViewOperations, changeRequestHandler.GetChangeRequestLinkOptions)
	route("POST /services/search", handler.PermView, itServiceHandler.SearchITServices)
	route("POST /service-offerings/search", handler.PermView, serviceOfferingHandler.SearchServiceOfferings)
	route("POST /groups/search", handler.PermView, groupHandler.SearchGroups)
	// One group and its members -- what opens from a change request approval
	// stage's assignment group. A "group" id (from the approvals response), not a
	// team id; internal staff only (entity-service refuses anyone else).
	route("GET /groups/{id}", handler.PermView, groupHandler.GetGroup)
	// MTTR report: the dashboard builder's "mttr" resourceType, same read
	// audience as the other aggregate widgets (e.g. /cases/feedback/aggregate).
	route("GET /reports/mttr", handler.PermView, mttrReportHandler.GetMTTRReport)

	// Customer engagement allocations: the list, one allocation, and the status
	// updates written against it. Pure pass-through; entity-service restricts all
	// of it to internal staff and lets only the allocated engineer post an update,
	// so posting is an ordinary write here with no ownership check of its own.
	engagementAllocationHandler := handler.NewEngagementAllocationHandler(customerEntityClient)
	route("POST /engagement-allocations/search", handler.PermView, engagementAllocationHandler.SearchEngagementAllocations)
	route("GET /engagement-allocations/{id}", handler.PermView, engagementAllocationHandler.GetEngagementAllocation)
	route("GET /engagement-allocations/{id}/updates", handler.PermView, engagementAllocationHandler.ListEngagementAllocationUpdates)
	route("POST /engagement-allocations/{id}/updates", handler.PermWrite, engagementAllocationHandler.CreateEngagementAllocationUpdate)

	// Team Schedule. Most routes sit under view: any role that can see the
	// portal can see who is on the rota. The six rota reads use
	// PermViewSmeSchedule instead, which also admits product_team, narrowed
	// to its own SME teams by ScheduleHandler.WithSmeScope. Editing the rota
	// is a lead's job and has its own permissions.
	// One SCIM phone cache for the Case Paging reads: the paging chain and the
	// readiness strip ask about the same people.
	// Case Paging reads a person's profile number from entity-service
	// ("user".phone). Until that column has been filled from Asgardeo for
	// everyone, people it has no number for are also looked up in SCIM;
	// PAGING_PHONE_SCIM_FALLBACK=false turns that off.
	pagingPhones := handler.NewPagingPhoneChecker(scimClient).
		WithSCIMFallback(strings.TrimSpace(os.Getenv("PAGING_PHONE_SCIM_FALLBACK")) != "false")
	scheduleHandler := handler.NewScheduleHandler(customerEntityClient).WithPagingPhones(pagingPhones).WithSmeScope(accessGuard, customerEntityClient)
	rotaGenerateHandler := handler.NewRotaGenerateHandler(customerEntityClient)
	route("GET /team-schedule/catalogue", handler.PermViewSmeSchedule, scheduleHandler.GetScheduleCatalogue)
	route("POST /team-schedule/assignments/search", handler.PermViewSmeSchedule, scheduleHandler.SearchScheduleAssignments)
	route("POST /team-schedule/absences/search", handler.PermViewSmeSchedule, scheduleHandler.SearchScheduleAbsences)
	route("POST /team-schedule/engagement-allocations/search", handler.PermViewSmeSchedule, scheduleHandler.SearchScheduleEngagementAllocations)
	route("POST /team-schedule/public-holidays/search", handler.PermViewSmeSchedule, scheduleHandler.SearchSchedulePublicHolidays)
	// The holiday editor: anyone may read it; adding and removing a day is for a
	// portal or rota admin, which entity-service decides (403 with its reason).
	route("GET /team-schedule/public-holidays", handler.PermView, scheduleHandler.ListPublicHolidays)
	route("POST /team-schedule/public-holidays", handler.PermWrite, scheduleHandler.AddPublicHolidays)
	route("DELETE /team-schedule/public-holidays/{country}/{date}", handler.PermWrite, scheduleHandler.DeletePublicHoliday)
	route("POST /team-schedule/holiday-availability/search", handler.PermView, scheduleHandler.SearchHolidayAvailability)
	// Confirming a team's holiday availability (CRE): entity-service allows
	// the team's lead, its rota manager, a CRE rota admin or an admin.
	route("PUT /team-schedule/holiday-availability/{teamKey}/{date}/confirmation", handler.PermWrite, scheduleHandler.ConfirmHolidayAvailability)
	route("DELETE /team-schedule/holiday-availability/{teamKey}/{date}/confirmation", handler.PermWrite, scheduleHandler.WithdrawHolidayAvailability)
	route("GET /team-schedule/on-duty", handler.PermView, scheduleHandler.GetScheduleOnDuty)

	// Lead edit. PermWrite keeps the control away from a caller who could not
	// use it at all; whether this particular person leads this particular team
	// is decided by entity-service, which has the membership to decide it.
	route("POST /team-schedule/assignments", handler.PermWrite, scheduleHandler.CreateScheduleAssignment)
	route("PATCH /team-schedule/assignments/{id}", handler.PermWrite, scheduleHandler.UpdateScheduleAssignment)
	route("DELETE /team-schedule/assignments/{id}", handler.PermWrite, scheduleHandler.DeleteScheduleAssignment)
	route("GET /team-schedule/activity", handler.PermView, scheduleHandler.GetScheduleActivity)
	route("GET /team-schedule/edit-markers", handler.PermViewSmeSchedule, scheduleHandler.GetScheduleEditMarkers)
	route("GET /team-schedule/my-lead-teams", handler.PermView, scheduleHandler.GetMyLeadTeams)
	// Case Paging tab: who is on each tier of the paging chain, one change to
	// it, and whether every chain has someone to page over the coming days.
	route("GET /team-schedule/paging-chain", handler.PermView, scheduleHandler.GetPagingChain)
	route("PATCH /team-schedule/paging-chain/members/{id}", handler.PermWrite, scheduleHandler.UpdatePagingMember)
	pagingReadinessHandler := handler.NewPagingReadinessHandler(customerEntityClient, pagingPhones)
	route("GET /team-schedule/paging-readiness", handler.PermView, pagingReadinessHandler.GetPagingReadiness)
	// Alert Settings SME tab: the SME leads called for a P0 Git issue opened
	// from a CRE case, and the settings. entity-service decides who may change it.
	smeGitIssueAlertsHandler := handler.NewSMEGitIssueAlertsHandler(customerEntityClient)
	route("GET /team-schedule/sme-git-issue-alerts", handler.PermView, smeGitIssueAlertsHandler.Get)
	route("PUT /team-schedule/sme-git-issue-alerts/settings", handler.PermWrite, smeGitIssueAlertsHandler.PutSettings)
	route("PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}", handler.PermWrite, smeGitIssueAlertsHandler.PutLead)
	route("DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}", handler.PermWrite, smeGitIssueAlertsHandler.DeleteLead)
	route("POST /team-schedule/sme-git-issue-alerts/teams", handler.PermWrite, smeGitIssueAlertsHandler.CreateTeam)
	route("PATCH /team-schedule/sme-git-issue-alerts/teams/{teamKey}", handler.PermWrite, smeGitIssueAlertsHandler.PatchTeam)
	route("PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}", handler.PermWrite, smeGitIssueAlertsHandler.PutMember)
	route("DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}", handler.PermWrite, smeGitIssueAlertsHandler.DeleteMember)
	route("PUT /team-schedule/paging-contacts/{userId}", handler.PermWrite, scheduleHandler.PutPagingContact)
	route("DELETE /team-schedule/paging-contacts/{userId}", handler.PermWrite, scheduleHandler.DeletePagingContact)
	route("POST /team-schedule/paging-contacts/{userId}/test", handler.PermWrite, scheduleHandler.TestPagingContact)
	// "Stop call alerts": stop a running call chain by hand. entity-service
	// decides who may (rota admins, the portal admin, the CRE and CS heads,
	// and the Americas Team Lead for a case).
	// PermView, not PermWrite: a rota admin may be a Viewer, and the stop is
	// entity-service's check alone, as the permission read is.
	callAlertStopHandler := handler.NewCallAlertStopHandler(customerEntityClient)
	route("GET /call-alert-stops/permission", handler.PermView, callAlertStopHandler.GetPermission)
	route("POST /call-alert-stops", handler.PermView, callAlertStopHandler.Stop)
	route("GET /call-alert-chains", handler.PermView, callAlertStopHandler.ListChains)
	route("POST /team-schedule/assignments/apply", handler.PermWrite, scheduleHandler.ApplyScheduleRange)
	route("POST /team-schedule/absences/apply", handler.PermWrite, scheduleHandler.ApplyScheduleAbsence)
	route("POST /team-schedule/engagement-allocations/dismiss", handler.PermWrite, scheduleHandler.DismissScheduleEngagementAllocation)
	route("DELETE /team-schedule/absences/{id}", handler.PermWrite, scheduleHandler.DeleteScheduleAbsence)
	route("POST /team-schedule/absence-kinds", handler.PermWrite, scheduleHandler.CreateScheduleAbsenceKind)
	route("DELETE /team-schedule/absence-kinds/{code}", handler.PermWrite, scheduleHandler.DeleteScheduleAbsenceKind)
	// "Generate month": a lead of the SaaS SRE rota works a month out from
	// the availability marked on it. Who may is entity-service's decision.
	route("POST /team-schedule/rotas/{code}/generate", handler.PermWrite, rotaGenerateHandler.GenerateRotaMonth)
	route("GET /team-schedule/rotas/{code}/night-crew", handler.PermView, rotaGenerateHandler.GetRotaNightCrew)
	route("PUT /team-schedule/rotas/{code}/special-rotation", handler.PermWrite, rotaGenerateHandler.SetRotaSpecialRotation)
	route("POST /team-schedule/rotas/{code}/import", handler.PermWrite, rotaGenerateHandler.ImportRota)
	// Rota access tab: rota admins (one family each) and each team's rota
	// marker. Granting rota admin is for the portal's admins -- a CSM admin by
	// sign-in role, or a portal admin by the global admin role in the
	// database, whom this guard cannot see -- so it is PermWrite and
	// entity-service decides. A team's marker is named by an admin, the
	// family's rota admin or the team's lead, likewise decided there.
	rotaAccessHandler := handler.NewRotaAccessHandler(customerEntityClient)
	// Skill management: My Skills, the All Skills catalogue, the Skill Manager
	// and the admin's catalogue edits. The floor here only keeps the control
	// away from a caller who could not use it at all (PermWrite for every
	// change); who may add a skill to the catalogue or read everybody's skills
	// is entity-service's decision, made from the forwarded user token.
	skillHandler := handler.NewSkillHandler(customerEntityClient)
	route("GET /skills/levels", handler.PermView, skillHandler.GetSkillLevels)
	route("GET /skills/categories", handler.PermView, skillHandler.GetSkillCategories)
	route("POST /skills/search", handler.PermView, skillHandler.SearchSkills)
	route("GET /skills/me", handler.PermView, skillHandler.GetMySkills)
	route("GET /skills/me/history", handler.PermView, skillHandler.GetMySkillHistory)
	route("POST /skills/users/search", handler.PermView, skillHandler.SearchUserSkills)
	route("GET /skills/{id}", handler.PermView, skillHandler.GetSkill)
	route("POST /skills", handler.PermWrite, skillHandler.CreateSkill)
	route("PATCH /skills/{id}", handler.PermWrite, skillHandler.UpdateSkill)
	route("POST /skills/me", handler.PermWrite, skillHandler.AddMySkill)
	route("PUT /skills/me/{skillId}", handler.PermWrite, skillHandler.SetMySkillLevel)
	route("DELETE /skills/me/{skillId}", handler.PermWrite, skillHandler.RemoveMySkill)
	// Skill management: who may use the directory, review requests or manage
	// the catalogue is entity-service's decision (each is a capability held by
	// admins plus a configured role list); these floors only keep the routes
	// from a caller who could use none of them.
	route("GET /skills/me/capabilities", handler.PermView, skillHandler.GetMySkillCapabilities)
	route("POST /skills/categories", handler.PermWrite, skillHandler.CreateSkillCategory)
	route("PATCH /skills/categories/{id}", handler.PermWrite, skillHandler.UpdateSkillCategory)
	route("POST /skills/requests/check", handler.PermView, skillHandler.CheckSkillRequest)
	route("POST /skills/requests", handler.PermWrite, skillHandler.CreateSkillRequest)
	route("GET /skills/requests/mine", handler.PermView, skillHandler.ListMySkillRequests)
	route("POST /skills/requests/search", handler.PermView, skillHandler.SearchSkillRequests)
	route("POST /skills/requests/{id}/withdraw", handler.PermWrite, skillHandler.WithdrawSkillRequest)
	route("POST /skills/requests/{id}/approve", handler.PermWrite, skillHandler.ApproveSkillRequest)
	route("POST /skills/requests/{id}/reject", handler.PermWrite, skillHandler.RejectSkillRequest)
	route("POST /skills/directory/search", handler.PermView, skillHandler.SearchSkillDirectory)
	route("GET /skills/users/{userId}", handler.PermView, skillHandler.GetUserSkillProfile)
	route("GET /skills/users/{userId}/history", handler.PermView, skillHandler.GetUserSkillHistory)

	route("GET /team-schedule/rota-access", handler.PermView, rotaAccessHandler.GetRotaAccess)
	route("PUT /team-schedule/rota-access/admins/{family}/{userId}", handler.PermWrite, rotaAccessHandler.PutRotaAdmin)
	route("DELETE /team-schedule/rota-access/admins/{family}/{userId}", handler.PermWrite, rotaAccessHandler.DeleteRotaAdmin)
	route("PUT /team-schedule/rota-access/markers/{teamKey}/{userId}", handler.PermWrite, rotaAccessHandler.PutRotaMarker)
	route("DELETE /team-schedule/rota-access/markers/{teamKey}/{userId}", handler.PermWrite, rotaAccessHandler.DeleteRotaMarker)
	// Who is on a team: a CSM admin, or the rota admin of the team's family
	// (no portal admin), so PermWrite and entity-service decides.
	route("PUT /team-schedule/teams/{teamKey}/members/{userId}", handler.PermWrite, rotaAccessHandler.PutTeamMember)
	route("DELETE /team-schedule/teams/{teamKey}/members/{userId}", handler.PermWrite, rotaAccessHandler.DeleteTeamMember)
	// A member's role and Case Alerts tier, and moving them to another team:
	// CSM admin only, which entity-service enforces, so PermWrite like the
	// add and remove above.
	route("PATCH /team-schedule/teams/{teamKey}/members/{userId}", handler.PermWrite, rotaAccessHandler.PatchTeamMember)
	route("POST /team-schedule/teams/{teamKey}/members/{userId}/move", handler.PermWrite, rotaAccessHandler.MoveTeamMember)
	// Rota Reminders card on the Rota access tab: a family's rota reminder
	// settings. Changed by a CSM admin or the family's rota admin, who is no
	// portal admin, so PermWrite and entity-service decides.
	rotaReminderSettingsHandler := handler.NewRotaReminderSettingsHandler(customerEntityClient)
	route("GET /team-schedule/reminder-settings/{family}", handler.PermView, rotaReminderSettingsHandler.GetRotaReminderSettings)
	route("PUT /team-schedule/reminder-settings/{family}", handler.PermWrite, rotaReminderSettingsHandler.PutRotaReminderSettings)
	// "Send now" on the same card: queued for the scheduled task's next run.
	// Asked for by a CSM admin or the family's rota admin; entity-service
	// decides. Its claim and report are the task's and are not proxied.
	rotaReminderRequestHandler := handler.NewRotaReminderRequestHandler(customerEntityClient)
	route("GET /team-schedule/reminder-requests/{family}", handler.PermView, rotaReminderRequestHandler.ListRotaReminderRequests)
	route("POST /team-schedule/reminder-requests/{family}", handler.PermWrite, rotaReminderRequestHandler.CreateRotaReminderRequest)
	// Alert Settings tab settings: chat rooms, group routes and ladder values.
	// entity-service decides who may see or change them; the runtime read with
	// the webhook URLs opened is for csm-notification-service only and is not
	// proxied.
	caseAlertSettingsHandler := handler.NewCaseAlertSettingsHandler(customerEntityClient)
	route("GET /team-schedule/case-alerts/settings", handler.PermView, caseAlertSettingsHandler.GetCaseAlertSettings)
	route("PUT /team-schedule/case-alerts/settings/rooms", handler.PermWrite, caseAlertSettingsHandler.PutCaseAlertRoom)
	route("PUT /team-schedule/case-alerts/settings/rooms/{roomId}/webhook", handler.PermWrite, caseAlertSettingsHandler.PutCaseAlertWebhook)
	route("DELETE /team-schedule/case-alerts/settings/rooms/{roomId}", handler.PermWrite, caseAlertSettingsHandler.DeleteCaseAlertRoom)
	route("POST /team-schedule/case-alerts/settings/rooms/{roomId}/test", handler.PermWrite, caseAlertSettingsHandler.TestCaseAlertRoom)
	route("PUT /team-schedule/case-alerts/settings/routes", handler.PermWrite, caseAlertSettingsHandler.PutCaseAlertRoute)
	route("DELETE /team-schedule/case-alerts/settings/routes/{routeId}", handler.PermWrite, caseAlertSettingsHandler.DeleteCaseAlertRoute)
	route("PUT /team-schedule/case-alerts/settings/values", handler.PermWrite, caseAlertSettingsHandler.PutCaseAlertValues)
	route("DELETE /team-schedule/case-alerts/settings/values/{valueId}", handler.PermWrite, caseAlertSettingsHandler.DeleteCaseAlertValue)
	// ABT case alert spaces: Chat spaces for one CRE ABT's cases or every ABT's.
	// entity-service decides who may; its runtime read with the webhook URLs is
	// csm-notification-service's and is not proxied.
	abtAlertRulesHandler := handler.NewABTAlertRulesHandler(customerEntityClient)
	route("GET /team-schedule/abt-alerts/rules", handler.PermView, abtAlertRulesHandler.ListABTAlertRules)
	route("POST /team-schedule/abt-alerts/rules", handler.PermWrite, abtAlertRulesHandler.CreateABTAlertRule)
	route("PATCH /team-schedule/abt-alerts/rules/{ruleId}", handler.PermWrite, abtAlertRulesHandler.UpdateABTAlertRule)
	route("DELETE /team-schedule/abt-alerts/rules/{ruleId}", handler.PermWrite, abtAlertRulesHandler.DeleteABTAlertRule)
	route("POST /team-schedule/abt-alerts/rules/{ruleId}/test", handler.PermWrite, abtAlertRulesHandler.TestABTAlertRule)
	// Operations > Change requests > Standard changes: the CAB-approved standard change templates and the
	// proposals that create, revise or retire them. Reading is for whoever sees
	// Operations; every write is checked again by entity-service (the proposer edits
	// and submits, a CAB member decides, the owner or the CAB suspends).
	standardChangeHandler := handler.NewStandardChangeHandler(customerEntityClient)
	route("POST /standard-change-templates/search", handler.PermViewOperations, standardChangeHandler.SearchTemplates)
	route("GET /standard-change-templates/{id}", handler.PermViewOperations, standardChangeHandler.GetTemplate)
	route("GET /standard-change-templates/{id}/versions/{versionId}", handler.PermViewOperations, standardChangeHandler.GetTemplateVersion)
	route("POST /standard-change-templates/{id}/suspend", handler.PermWrite, standardChangeHandler.SuspendTemplate)
	route("POST /standard-change-templates/{id}/resume", handler.PermWrite, standardChangeHandler.ResumeTemplate)
	route("POST /standard-change-templates/{id}/clear-review", handler.PermWrite, standardChangeHandler.ClearTemplateReview)
	route("POST /standard-change-proposals", handler.PermWrite, standardChangeHandler.CreateProposal)
	route("POST /standard-change-proposals/search", handler.PermViewOperations, standardChangeHandler.SearchProposals)
	route("GET /standard-change-proposals/{id}", handler.PermViewOperations, standardChangeHandler.GetProposal)
	route("PATCH /standard-change-proposals/{id}", handler.PermWrite, standardChangeHandler.UpdateProposal)
	route("POST /standard-change-proposals/{id}/submit", handler.PermWrite, standardChangeHandler.SubmitProposal)
	route("POST /standard-change-proposals/{id}/withdraw", handler.PermWrite, standardChangeHandler.WithdrawProposal)
	route("POST /standard-change-proposals/{id}/decision", handler.PermWrite, standardChangeHandler.DecideProposal)

	// WSO2 Cloud > Requests: changes to a WSO2 Cloud organization or user,
	// raised by one person and approved or rejected by another. Reading is for
	// staff who see Operations; raising and cancelling (the requester or an
	// admin, checked in the handler) are PermWrite; approving and rejecting are
	// the wso2_cloud_approver role or admin. entity-service checks again that a
	// request is pending and that nobody approves their own.
	wso2CloudRequestHandler := handler.NewWso2CloudRequestHandler(customerEntityClient, wso2Cloud.Applier).
		WithAccessGuard(accessGuard).WithSubscriptions(wso2Cloud.Subscriptions, wso2Cloud.Regions).WithPlans(wso2CloudPlans).
		WithAICredits(wso2Cloud.AICredits).WithDirectory(wso2Cloud.Directory).
		WithDirectoryRateLimit(handler.NewGenerateRateLimiter(wso2CloudDirectoryLimits.PerMinute, wso2CloudDirectoryLimits.PerDay)).
		WithBillingReadLimit(handler.NewGenerateRateLimiter(wso2CloudBillingLimits.PerMinute, wso2CloudBillingLimits.PerDay))
	route("POST /wso2-cloud-requests", handler.PermWrite, wso2CloudRequestHandler.CreateRequest)
	route("POST /wso2-cloud-requests/search", handler.PermViewOperations, wso2CloudRequestHandler.SearchRequests)
	route("GET /wso2-cloud-requests/{id}", handler.PermViewOperations, wso2CloudRequestHandler.GetRequest)
	route("POST /wso2-cloud-requests/{id}/resolve", handler.PermApproveWso2CloudRequest, wso2CloudRequestHandler.ResolveRequest)
	route("DELETE /wso2-cloud-requests/{id}", handler.PermWrite, wso2CloudRequestHandler.CancelRequest)
	route("PUT /wso2-cloud-requests/{id}/salesforce-link", handler.PermApproveWso2CloudRequest, wso2CloudRequestHandler.LinkSalesforce)
	// What an upgrade request can name: the organization's subscriptions (read
	// from WSO2 Cloud) and the configured Enterprise plans.
	route("GET /wso2-cloud/organizations/{orgId}/subscriptions", handler.PermViewOperations, wso2CloudRequestHandler.ListSubscriptions)
	route("GET /wso2-cloud/plans", handler.PermViewOperations, wso2CloudRequestHandler.ListPlans)
	// Who a request's org or user is: read from WSO2 Cloud's Directory API each
	// time, because its terms say not to store names, handles or emails.
	// PermUsePlg, as PLG's reveal of the same: not every Operations reader.
	route("GET /wso2-cloud/organizations/{orgId}", handler.PermUsePlg, wso2CloudRequestHandler.GetOrganization)
	route("POST /wso2-cloud/organizations/lookup", handler.PermUsePlg, wso2CloudRequestHandler.LookupOrganization)
	route("GET /wso2-cloud/users/{userId}", handler.PermUsePlg, wso2CloudRequestHandler.GetUser)
	route("GET /wso2-cloud/regions", handler.PermViewOperations, wso2CloudRequestHandler.ListRegions)
	route("GET /wso2-cloud/ai-credits", handler.PermViewOperations, wso2CloudRequestHandler.ListAICredits)
	route("GET /wso2-cloud/ai-credits/stats", handler.PermViewOperations, wso2CloudRequestHandler.GetAICreditStats)
	route("GET /wso2-cloud/organizations/{orgId}/ai-credit-overrides", handler.PermViewOperations, wso2CloudRequestHandler.ListAICreditOverrides)
	route("GET /wso2-cloud/organizations/{orgId}/salesforce", handler.PermViewOperations, wso2CloudRequestHandler.GetOrganizationSalesforce)
	route("GET /wso2-cloud/organizations/{orgId}/monthly-active-users", handler.PermViewOperations, wso2CloudRequestHandler.GetOrganizationMAU)
	route("GET /wso2-cloud/salesforce-accounts/{accountId}", handler.PermViewOperations, wso2CloudRequestHandler.GetSalesforceAccount)

	// Operations > Runbooks: the alert-name to runbook catalog new incidents are matched against.
	runbookHandler := handler.NewRunbookHandler(customerEntityClient)
	route("GET /runbooks", handler.PermViewOperations, runbookHandler.ListRunbooks)
	route("POST /runbooks", handler.PermWrite, runbookHandler.CreateRunbook)
	route("POST /runbooks/import", handler.PermWrite, runbookHandler.ImportRunbooks)
	route("PUT /runbooks/{id}", handler.PermWrite, runbookHandler.UpdateRunbook)
	route("DELETE /runbooks/{id}", handler.PermWrite, runbookHandler.DeleteRunbook)
	bannerHandler := handler.NewBannerHandler(customerEntityClient)
	route("GET /portal-banners", handler.PermView, bannerHandler.ListCSMBanners)
	route("GET /portal-banners/manage", handler.PermAdmin, bannerHandler.ListManagedBanners)
	route("POST /portal-banners", handler.PermAdmin, bannerHandler.CreateBanner)
	route("PUT /portal-banners/{id}", handler.PermAdmin, bannerHandler.UpdateBanner)

	// Approval requests: a banner or announcement needs an approver's sign-off
	// before it can go out. Reading is PermViewApprovals (every PermView holder
	// plus the approver role); deciding is PermApproveRequest (approver or admin;
	// entity-service refuses the requester deciding their own); asking for a
	// banner is admin-only, like every banner write; cancelling is any writer,
	// and entity-service holds it to the requester.
	approvalHandler := handler.NewApprovalRequestHandler(customerEntityClient, approverEmails)
	route("GET /approval-requests", handler.PermViewApprovals, approvalHandler.ListApprovalRequests)
	route("POST /approval-requests", handler.PermAdmin, approvalHandler.CreateApprovalRequest)
	route("GET /approval-requests/{id}", handler.PermViewApprovals, approvalHandler.GetApprovalRequest)
	route("POST /approval-requests/{id}/approve", handler.PermApproveRequest, approvalHandler.ApproveApprovalRequest)
	route("POST /approval-requests/{id}/reject", handler.PermApproveRequest, approvalHandler.RejectApprovalRequest)
	route("POST /approval-requests/{id}/cancel", handler.PermWrite, approvalHandler.CancelApprovalRequest)

	slaEngineHandler := handler.NewSLAEngineHandler(customerEntityClient)
	route("GET /sla-status/manage", handler.PermAdmin, slaEngineHandler.SearchActiveSLAStatusesManage)
	route("POST /sla-engine/recalculate", handler.PermAdmin, slaEngineHandler.RequestRecalculation)
	route("POST /cases/{id}/sla/recalculate", handler.PermAdmin, slaEngineHandler.RecalculateCasePauseTotals)
	route("POST /configuration-items/search", handler.PermView, configurationItemHandler.SearchConfigurationItems)
	route("POST /time-cards/search", handler.PermTimeCardsAndUpdates, timeCardHandler.SearchTimeCards)
	route("POST /time-cards/aggregate", handler.PermViewTimeCardTotals, timeCardHandler.AggregateTimeCards)
	route("POST /time-cards", handler.PermTimeCardsAndUpdates, timeCardHandler.CreateTimeCard)
	route("PATCH /time-cards/{id}", handler.PermTimeCardsAndUpdates, timeCardHandler.UpdateTimeCard)
	route("DELETE /time-cards/{id}", handler.PermTimeCardsAndUpdates, timeCardHandler.DeleteTimeCard)
	route("POST /catalogs/search", handler.PermView, catalogHandler.SearchCatalogs)
	route("GET /catalogs/{catalogId}/items/{catalogItemId}/variables", handler.PermView, catalogHandler.GetCatalogItemVariables)
	route("POST /products/vulnerabilities/search", handler.PermViewSecurityCenter, productVulnerabilityHandler.SearchProductVulnerabilities)
	route("GET /products/vulnerabilities/meta", handler.PermViewSecurityCenter, productVulnerabilityHandler.GetVulnerabilityMeta)
	route("GET /products/vulnerabilities/{id}", handler.PermViewSecurityCenter, productVulnerabilityHandler.GetProductVulnerability)
	route("GET /conversations/{id}/messages", handler.PermView, conversationHandler.GetConversationMessages)
	route("POST /conversations/search", handler.PermView, conversationHandler.SearchConversations)
	route("POST /slas/search", handler.PermView, taskSlaHandler.SearchTaskSlas)
	route("GET /slas/{id}", handler.PermView, taskSlaHandler.GetTaskSla)
	route("POST /cases/{caseId}/tasks/search", handler.PermView, taskHandler.SearchCaseTasks)
	route("POST /tasks/search", handler.PermView, taskHandler.SearchTasks)
	route("GET /tasks/{id}", handler.PermView, taskHandler.GetTask)
	route("POST /cases/{caseId}/tasks", handler.PermWrite, taskHandler.CreateCaseTask)
	route("PATCH /tasks/{id}", handler.PermWrite, taskHandler.UpdateTask)
	route("POST /incidents/search", handler.PermViewIncidents, incidentHandler.SearchIncidents)
	route("POST /incidents/aggregate", handler.PermViewIncidents, incidentHandler.AggregateIncidents)
	route("POST /incidents", handler.PermWrite, incidentHandler.CreateIncident)
	route("GET /incidents/create-defaults", handler.PermViewIncidents, incidentHandler.GetIncidentCreateDefaults)
	route("GET /incidents/{id}", handler.PermViewIncidents, incidentHandler.GetIncident)
	route("PATCH /incidents/{id}", handler.PermAssignIncident, incidentHandler.PatchIncident)
	route("POST /incidents/{id}/comments", handler.PermCreateIncidentComment, incidentHandler.CreateIncidentComment)
	route("POST /incidents/{id}/comments/search", handler.PermViewIncidents, incidentHandler.SearchIncidentComments)
	route("POST /incidents/{id}/activities/search", handler.PermViewIncidents, incidentHandler.SearchIncidentActivities)
	route("POST /incidents/{id}/specialist-handoffs", handler.PermWrite, incidentHandler.HandOffIncidentToSpecialist)
	route("GET /specialist-handoff-teams", handler.PermViewOperations, incidentHandler.ListSpecialistHandoffTeams)
	route("GET /alerts/{id}", handler.PermViewOperations, alertHandler.GetAlert)
	route("GET /smart-alerts/{id}", handler.PermViewOperations, alertHandler.GetSmartAlert)
	route("POST /sre-alerts/search", handler.PermViewOperations, sreAlertHandler.SearchSreAlerts)
	route("GET /sre-alerts/facets", handler.PermViewOperations, sreAlertHandler.GetSreAlertFacets)
	route("GET /sre-alerts/{id}", handler.PermViewOperations, sreAlertHandler.GetSreAlert)
	route("GET /incidents/{id}/deployment-alerts", handler.PermViewOperations, sreAlertHandler.GetIncidentDeploymentAlerts)
	route("GET /incidents/{id}/smart-incident", handler.PermViewOperations, sreAlertHandler.GetIncidentSmartIncident)
	route("POST /change-requests/{id}/comments", handler.PermWrite, changeRequestHandler.CreateChangeRequestComment)
	route("POST /change-requests/{id}/comments/search", handler.PermViewOperations, changeRequestHandler.SearchChangeRequestComments)
	route("POST /problems", handler.PermWrite, problemHandler.CreateProblem)
	route("GET /problems/{id}", handler.PermViewOperations, problemHandler.GetProblem)
	route("PATCH /problems/{id}", handler.PermWrite, problemHandler.PatchProblem)
	route("POST /problems/search", handler.PermViewOperations, problemHandler.SearchProblems)
	route("POST /problems/aggregate", handler.PermViewOperations, problemHandler.AggregateProblems)
	route("GET /incident-tasks/{id}", handler.PermViewOperations, incidentTaskHandler.GetIncidentTask)
	route("PATCH /incident-tasks/{id}", handler.PermWrite, incidentTaskHandler.PatchIncidentTask)
	route("POST /incident-tasks/search", handler.PermViewOperations, incidentTaskHandler.SearchIncidentTasks)
	route("POST /incident-tasks/aggregate", handler.PermViewOperations, incidentTaskHandler.AggregateIncidentTasks)
	route("POST /outages", handler.PermWrite, outageHandler.CreateOutage)
	route("POST /outages/search", handler.PermViewOperations, outageHandler.SearchOutages)
	// Registered before the {id} wildcard purely for readability — net/http's
	// ServeMux resolves by specificity, not registration order, so this
	// literal path wins over the wildcard regardless.
	route("GET /outages/metadata", handler.PermViewOperations, outageHandler.GetOutageMetadata)
	route("GET /outages/{id}", handler.PermViewOperations, outageHandler.GetOutage)
	route("PATCH /outages/{id}", handler.PermWrite, outageHandler.PatchOutage)
	route("POST /outages/{id}/communications", handler.PermWrite, outageHandler.AddOutageCommunication)
	route("POST /outages/{id}/communications/search", handler.PermViewOperations, outageHandler.SearchOutageCommunications)
	// Alert mute rules: 1:1 proxies to entity-service. GET /alert-mute-rules/active is
	// deliberately not exposed here; alert-core reads it via csm-integration-service.
	route("POST /alert-mute-rules/search", handler.PermViewOperations, alertMuteRuleHandler.SearchAlertMuteRules)
	route("GET /alert-mute-rules/{id}", handler.PermViewOperations, alertMuteRuleHandler.GetAlertMuteRule)
	route("GET /alert-mute-rules/{id}/muted-alerts", handler.PermViewOperations, alertMuteRuleMutedAlertsHandler.ListMutedAlerts)
	route("GET /alert-field-values", handler.PermViewOperations, alertMuteRuleMutedAlertsHandler.ListAlertFieldValues)
	route("GET /alert-mute-rules/muted-counts", handler.PermViewOperations, alertMuteRuleMutedAlertsHandler.ListMutedCounts)
	route("POST /alert-mute-rules", handler.PermWrite, alertMuteRuleHandler.CreateAlertMuteRule)
	route("PATCH /alert-mute-rules/{id}", handler.PermWrite, alertMuteRuleHandler.PatchAlertMuteRule)
	route("POST /alert-mute-rules/{id}/extend", handler.PermWrite, alertMuteRuleHandler.ExtendAlertMuteRule)
	route("POST /alert-mute-rules/{id}/end", handler.PermWrite, alertMuteRuleHandler.EndAlertMuteRule)
	route("DELETE /alert-mute-rules/{id}", handler.PermWrite, alertMuteRuleHandler.DeleteAlertMuteRule)
	// Called manually today; not yet wired into real incident/case creation.
	route("POST /notifications/google-chat/alerts", handler.PermWrite, notificationHandler.PostGoogleChatAlert)

	// Viewer-audience routes -- see viewerHandlers above. Always registered,
	// and every one of them is entity-service-backed, except that GET /files
	// and GET /files/search read Google Drive, an upstream that is
	// independently optional and fails at call time when unconfigured. None of the routes below carry a /spl/ prefix: the viewer
	// audience and csm-portal share one backend, so the prefix only ever
	// existed to avoid colliding with csm-portal's own, differently-shaped
	// case-management domain, and none of these routes do. Accounts,
	// projects, and cases (read/search/comment) go through the shared routes
	// above (/accounts, /projects, /cases) instead, gated by
	// PermViewSharedEntity like every other caller of those routes (see
	// PermViewSharedEntity's own doc comment) -- unlike GET /teams/{id}/members
	// above, which is a genuinely unconditional CS Portal route (see
	// teamHandler's own construction) and so is registered outside this
	// rule. The account-scoped escalation list stays here only because CS
	// Portal's own /cases/{id}/escalations is per-case, not per-account.
	//
	// Every route below is registered with PermViewerAccess (Viewer only),
	// EXCEPT the /usage-metrics/* routes further down, which are registered
	// directly on the broader PermUsageMetricsViewer instead -- see that
	// permission's own doc comment for why this one domain's audience is
	// wider than its siblings' -- the Customer Health routes (/customer-
	// health/* plus the GET /products and GET /abt-teams lists its filters
	// read), which use PermViewCustomerHealth so a cs_engineer or admin
	// reaches them without also holding Viewer, and the project reports
	// (GET /report-details, GET /generate-timelogs-breakdown-report and
	// GET /generate-sla-report), which use PermView.
	route("GET /accounts/{accountId}/escalations", handler.PermViewerAccess, viewerHandlers.accountEsc.GetAccountEscalations)
	route("GET /products", handler.PermViewCustomerHealth, viewerHandlers.lookups.GetProducts)
	route("GET /abt-teams", handler.PermViewCustomerHealth, viewerHandlers.lookups.GetABTTeams)
	route("GET /report-details", handler.PermView, viewerHandlers.reports.GetReportDetails)
	route("GET /generate-timelogs-breakdown-report", handler.PermView, viewerHandlers.reports.GenerateTimelogsBreakdownReport)
	route("GET /generate-sla-report", handler.PermView, viewerHandlers.reports.GenerateSLAReport)
	route("GET /user-info", handler.PermViewerAccess, viewerHandlers.userInfo.GetUserInfo)
	route("GET /files", handler.PermViewerAccess, viewerHandlers.files.ListFiles)
	route("GET /files/search", handler.PermViewerAccess, viewerHandlers.files.SearchFolder)
	route("GET /usage-metrics/projects", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetProjects)
	route("POST /usage-metrics/instances/metrics/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchInstanceMetrics)
	route("POST /usage-metrics/instances/metrics/stats", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetInstanceMetricsStats)
	route("POST /usage-metrics/instances/usages/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchInstanceUsages)
	route("POST /usage-metrics/instances/usages/stats", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetInstanceUsagesStats)
	route("POST /usage-metrics/deployments/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchDeployments)
	route("POST /usage-metrics/projects/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchProjects)
	route("POST /usage-metrics/license-downloads/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchLicenseDownloads)
	route("POST /usage-metrics/deployed-products/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchDeployedProducts)
	route("POST /usage-metrics/instances/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchInstances)
	route("POST /usage-metrics/deployed-products/{id}/metrics/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetDeployedProductMetrics)
	route("POST /usage-metrics/deployed-products/{id}/metrics/usage-counts/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetDeployedProductUsageCounts)
	route("POST /customer-health/summary", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetSummary)
	route("POST /customer-health/accounts/{accountSysId}/init-health-tracking", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.InitHealthTracking)
	route("GET /customer-health/accounts/{accountId}", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetAccountDetail)
	route("POST /customer-health/projects/{projectSysId}/risk", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.OpenRisk)
	route("PUT /customer-health/risks/{riskId}/close", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.CloseRisk)
	route("POST /customer-health/projects/{projectSysId}/mark-healthy", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.MarkHealthy)
	route("POST /customer-health/projects/{projectSysId}/revert-review", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.RevertReview)
	route("GET /customer-health/accounts/{accountSysId}/health-status", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetAccountHealthStatus)
	route("GET /customer-health/accounts/{accountSysId}/health-summary", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetAccountHealthSummary)
	route("GET /customer-health/projects/{projectSysId}/risk-history", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetProjectRiskHistory)
	route("POST /customer-health/risks/{riskId}/action-items", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.CreateActionItem)
	route("PUT /customer-health/action-items/{actionItemId}/status", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.UpdateActionItemStatus)
	route("PUT /customer-health/action-items/{actionItemId}", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.UpdateActionItem)
	route("GET /customer-health/risks/{riskId}/action-items", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetActionItemsByRisk)
	route("GET /customer-health/accounts/{accountSysId}/action-items", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetActionItemsByAccount)
	route("POST /customer-health/action-items/{actionItemId}/comments", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.CreateActionItemComment)
	route("GET /customer-health/action-items/{actionItemId}/comments", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetActionItemComments)

	// Built once and reused on both listeners below: Auth() does a real JWKS
	// fetch (when TokenValidatorEnabled), so calling it a second time would
	// duplicate that startup network round-trip and double the chance of a
	// transient JWKS hiccup aborting startup, for no benefit — both
	// listeners validate the exact same tokens the exact same way.
	authMiddleware := middleware.Auth(authCfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// PLG Customer Success Portal. Its config, entity-service client, services,
	// handlers, identity middleware and 26 plg/* routes are all assembled in
	// internal/plg — this is the only line of csm-portal's own wiring the merge
	// touches.
	//
	// Mounted on the same mux, so PLG runs inside the middleware chain below:
	// SecurityHeaders, CORS, CorrelationID and — the reason the merge is worth
	// doing — Auth. PLG's routes are JWT-validated by csm-portal, and the
	// X-PLG-User header the standalone build trusted no longer exists.
	//
	// PLG inherits entity-service's address and credentials rather than keeping
	// its own copy: it reaches the same service as the same OAuth2 application
	// as every other upstream client above. PLG_* overrides exist but are not
	// normally set.
	if err := plg.Mount(os.Getenv("PLG_CONFIG_FILE"), plgEntityDefaults, route); err != nil {
		slog.Error("failed to mount PLG", "err", err)
		os.Exit(1)
	}

	addr := ":" + mustPort("PORT", "8080")

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		slog.Error("failed to bind", "addr", addr, "err", err)
		os.Exit(1)
	}

	srv := &http.Server{
		// SecurityHeaders must stay outermost so its headers are present on
		// every response, including a CORS preflight — CORS runs next,
		// still ahead of Auth (see middleware.CORS's doc comment): a
		// preflight OPTIONS carries no x-jwt-assertion for Auth to accept.
		// In a real deployment Choreo's gateway supplies CORS itself, so
		// this is a no-op there; it matters when the gateway isn't in the
		// path (local development, where the browser calls this listener
		// directly). CORS_ALLOWED_ORIGINS is a comma-separated allow-list;
		// unset allows any origin (see middleware.CORS on why that's safe
		// here).
		Handler: middleware.SecurityHeaders(
			middleware.CORS(splitComma(os.Getenv("CORS_ALLOWED_ORIGINS")))(
				middleware.CorrelationID(
					authMiddleware(
						middleware.Logger(mux),
					),
				),
			),
		),
		ReadHeaderTimeout: 10 * time.Second,
		// REST_READ_TIMEOUT / REST_WRITE_TIMEOUT, default 60s each (raised from
		// 30s so slow upstream calls are not cut off).
		ReadTimeout:  reqTimeouts.RESTRead,
		WriteTimeout: reqTimeouts.RESTWrite,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Error("server exited", "err", err)
			os.Exit(1)
		}
	}()
	slog.Info("CSM Portal Backend started", "addr", addr)

	<-ctx.Done()
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var srvErr error
	if err := srv.Shutdown(shutdownCtx); err != nil {
		srvErr = err
	}
	// Let log collection starts still retrying finish within the shutdown window.
	caseHandler.WaitForLogCollection(shutdownCtx)
	if srvErr != nil {
		slog.Error("graceful shutdown failed", "err", srvErr)
		os.Exit(1)
	}

	slog.Info("CSM Portal Backend stopped")
}

// loadDashboards builds the dashboard registry from configuration, and exits
// the process on any failure. Every failure mode here is a misconfigured
// deploy, and the alternative — starting up with dashboards silently missing
// — is exactly the class of quiet failure this codebase keeps getting bitten
// by. It is deliberately fatal even though no other endpoint depends on the
// registry.
//
// Configuration, in precedence order:
//
//	DASHBOARDS_DIR         a directory of per-dashboard *.json files. Preferred.
//	DASHBOARDS_CONFIG      DEPRECATED single-variable JSON array. Used only
//	                       when DASHBOARDS_DIR is unset.
//	DASHBOARDS_HOT_RELOAD  Any strconv.ParseBool-true value (1, t, T, TRUE,
//	                       true, True) re-reads DASHBOARDS_DIR on every request
//	                       instead of serving the startup snapshot, so editing
//	                       a definition needs no restart. Local development
//	                       only; the default (unset/false) does the startup
//	                       read once and never touches the disk again. A
//	                       non-empty unparseable value warns and is false.
//	DASHBOARD_PRESETS_FILE a JSON file of presetKey -> literal filter fragment
//	                       ({"field":...,"op":...,"values":...}), shared
//	                       across every dashboard in DASHBOARDS_DIR (a
//	                       dashboard's own top-level "filterPresets" shadows a
//	                       same-named entry here). Only consulted on the
//	                       DASHBOARDS_DIR path — the deprecated
//	                       DASHBOARDS_CONFIG path has no directory of its own
//	                       to keep a presets file alongside. Unset is legal
//	                       and means no shared presets, same as unset
//	                       DASHBOARDS_DIR itself.
//	DASHBOARD_SECTIONS_FILE a JSON file of sectionKey -> {"displayName",
//	                       "widgets": [...]}, the shared, reusable widget
//	                       sections a dashboard pulls in by name with
//	                       "includeSections" so a section like "My Work" is
//	                       authored once instead of copy-pasted per
//	                       dashboard. Same scope rules as
//	                       DASHBOARD_PRESETS_FILE: DASHBOARDS_DIR path only,
//	                       unset is legal and means no shared sections.
//
// Neither DASHBOARDS_DIR nor DASHBOARDS_CONFIG set is legal and yields no
// dashboards: a deployment that has not configured any must still start and
// serve every other endpoint.
func loadDashboards() *dashboard.Registry {
	dir := strings.TrimSpace(os.Getenv("DASHBOARDS_DIR"))
	if dir == "" {
		dashboards, err := dashboard.ParseDashboardsConfig(os.Getenv("DASHBOARDS_CONFIG"))
		if err != nil {
			slog.Error("invalid DASHBOARDS_CONFIG", "err", err)
			os.Exit(1)
		}
		return dashboard.NewStaticRegistry(dashboards)
	}

	presetsFile := strings.TrimSpace(os.Getenv("DASHBOARD_PRESETS_FILE"))
	sectionsFile := strings.TrimSpace(os.Getenv("DASHBOARD_SECTIONS_FILE"))

	// ParseBool rather than a "true" string compare: the latter silently reads
	// 1, yes and on as OFF, and never reports a typo at all -- the operator
	// sets the variable, sees no hot reload and no log line, and has nothing to
	// go on. Unparseable is a warning, not fatal: hot reload is a local-dev
	// convenience, and refusing to boot over it would be worse than defaulting
	// to the safe (off) value.
	hotReload := false
	if raw := strings.TrimSpace(os.Getenv("DASHBOARDS_HOT_RELOAD")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			slog.Warn("DASHBOARDS_HOT_RELOAD is not a boolean; treating it as false",
				"value", raw, "expected", "1, t, T, TRUE, true, True, 0, f, F, FALSE, false, False")
		}
		hotReload = parsed
	}
	registry, err := dashboard.NewDirRegistry(dir, hotReload, presetsFile, sectionsFile)
	if err != nil {
		slog.Error("invalid dashboard definitions", "dir", dir, "presetsFile", presetsFile, "sectionsFile", sectionsFile, "err", err)
		os.Exit(1)
	}
	if hotReload {
		slog.Warn("DASHBOARDS_HOT_RELOAD is on: dashboard definitions are re-read from disk on every request. Intended for local development only",
			"dir", dir)
	}
	slog.Info("loaded dashboard definitions", "dir", dir, "presetsFile", presetsFile, "count", len(registry.Dashboards()), "hotReload", hotReload)
	return registry
}

// loadDirectory resolves the reference catalogues from environment
// configuration, once, at startup:
//
//	CSM_TEAM_REGISTRY  the team registry as
//	                   "teamKey|Display Name|FAMILY|creGroupId|sreGroupId" rows
//	                   separated by commas, where FAMILY is one of cre-abt,
//	                   cre, sre-abt, sre or sme (case insensitive) and FAMILY,
//	                   creGroupId, and sreGroupId are all optional. Unset means
//	                   no teams are configured; there is deliberately no
//	                   default, because team names are organisation vocabulary
//	                   that must not be committed here.
//	CSM_USER_ROLES     the assignable-role allow-list, comma separated. Unset
//	                   falls back to the committed default list.
//
// A malformed row is fatal and names the offending row. It has to be: a team
// silently dropped from the registry does not error anywhere -- it just removes
// that team from every picker and resolves its members to no team at all, which
// surfaces days later as "why is my dashboard wrong". An empty registry is
// legal and only warned about, so a deployment that has not configured one yet
// still starts and serves every other endpoint.
func loadDirectory() *directory.Directory {
	teams, err := directory.ParseTeamRegistry(os.Getenv("CSM_TEAM_REGISTRY"))
	if err != nil {
		slog.Error("invalid CSM_TEAM_REGISTRY", "err", err)
		os.Exit(1)
	}
	roles, err := directory.ParseRoles(os.Getenv("CSM_USER_ROLES"))
	if err != nil {
		slog.Error("invalid CSM_USER_ROLES", "err", err)
		os.Exit(1)
	}

	dir, err := directory.New(teams, roles)
	if err != nil {
		slog.Error("invalid reference configuration", "err", err)
		os.Exit(1)
	}

	if dir.TeamCount() == 0 {
		slog.Warn("team registry is empty: the team catalogue and every team filter will return nothing")
	}
	slog.Info("resolved reference catalogues", "teams", dir.TeamCount(), "roles", dir.RoleCount())
	return dir
}

// loadAccessConfig resolves, per portal role, the token role names that grant it:
//
//	AUTH_VIEWER_ROLES, AUTH_ESCALATOR_ROLES,
//	AUTH_ATTACHMENT_DOWNLOADER_ROLES, AUTH_USAGE_METRICS_VIEWER_ROLES,
//	AUTH_SUPPORT_ENGINEER_ROLES, AUTH_ADMIN_ROLES, AUTH_TIMECARD_APPROVER_ROLES,
//	AUTH_DASHBOARD_DESIGNER_ROLES, AUTH_SALES_SOLUTIONS_ROLES,
//	AUTH_WORKNOTE_CREATOR_ROLES, AUTH_COMMENT_UPDATER_ROLES, AUTH_ONBOARDING_LEAD_ROLES,
//	AUTH_PRODUCT_CATALOG_MANAGER_ROLES, AUTH_CS_LEAD_ROLES, AUTH_SECURITY_TEAM_ROLES,
//	AUTH_PRODUCT_TEAM_ROLES, AUTH_PROJECT_STATE_MANAGER_ROLES, AUTH_APPROVER_ROLES
//	    Each is a comma-separated list of role names; a caller whose token's
//	    "roles" claim holds any one of them has that role.
//
// There is deliberately no default: role names are organisation vocabulary
// that must not be committed here, the same reasoning CSM_TEAM_REGISTRY's own
// lack of a default follows. A role whose variable is unset or empty is held by
// nobody, and startup warns naming each one, since with none configured at all
// nobody can use the portal.
//
// AUTH_SALES_SOLUTIONS_ROLES, AUTH_WORKNOTE_CREATOR_ROLES,
// AUTH_COMMENT_UPDATER_ROLES, AUTH_ONBOARDING_LEAD_ROLES,
// AUTH_PRODUCT_CATALOG_MANAGER_ROLES, AUTH_WSO2_CLOUD_APPROVER_ROLES,
// AUTH_CS_LEAD_ROLES, AUTH_PRODUCT_TEAM_ROLES and AUTH_PROJECT_STATE_MANAGER_ROLES are
// unlike the rest: leaving any of them unset
// does not warn. sales_solutions is a normal, expected unconfigured state (CS
// Portal alone still works fine) rather than a misconfiguration nobody can
// use the portal at all without — see AccessConfig.SalesSolutions's own doc
// comment. worknote_creator and comment_updater are unconfigured-safe for the
// same reason as each other: CsEngineer/Admin already hold
// PermCreateWorkNote/PermUpdateDeleteComment regardless (see
// AccessConfig.WorknoteCreator's/CommentUpdater's own doc comments), so
// leaving either empty is purely "this extra role isn't provisioned yet,"
// never a state that locks anyone out. onboarding_lead is the same: admin
// already holds PermManageOnboarding regardless; product_catalog_manager:
// admin already holds PermManageProductCatalog regardless; wso2_cloud_approver:
// admin already holds PermApproveWso2CloudRequest; cs_lead: admin
// already holds PermViewProductDiscussionDashboard regardless; and
// product_team: cs_engineer/admin already hold PermViewIncidents/
// PermCreateIncidentComment regardless (see AccessConfig.ProductTeam's
// own doc comment).
func loadAccessConfig() handler.AccessConfig {
	var unset []string
	roles := func(name string) []string {
		configured := splitComma(os.Getenv(name))
		if len(configured) == 0 {
			unset = append(unset, name)
		}
		return configured
	}
	cfg := handler.AccessConfig{
		Viewer:               roles("AUTH_VIEWER_ROLES"),
		Escalator:            roles("AUTH_ESCALATOR_ROLES"),
		AttachmentDownloader: roles("AUTH_ATTACHMENT_DOWNLOADER_ROLES"),
		UsageMetricsViewer:   roles("AUTH_USAGE_METRICS_VIEWER_ROLES"),
		// The env var name stays AUTH_SUPPORT_ENGINEER_ROLES even though the
		// portal role itself was renamed to cs_engineer -- see
		// handler.AccessConfig.CsEngineer's own doc comment for why.
		CsEngineer:        roles("AUTH_SUPPORT_ENGINEER_ROLES"),
		Admin:             roles("AUTH_ADMIN_ROLES"),
		TimecardApprover:  roles("AUTH_TIMECARD_APPROVER_ROLES"),
		DashboardDesigner: roles("AUTH_DASHBOARD_DESIGNER_ROLES"),
		// Warns when unset (via roles()) on purpose, unlike the two optional
		// roles below: unset means only admin can create announcements.
		AnnouncementCreator: roles("AUTH_ANNOUNCEMENT_CREATOR_ROLES"),
		// Warns when unset like every other dedicated role above: unset means
		// nobody holds security_team, which is a real misconfiguration once
		// this role is meant to be in use (see handler.AccessConfig.SecurityTeam's
		// own doc comment) -- unlike SalesSolutions/WorknoteCreator/CommentUpdater
		// just below, cs_engineer/admin granting nothing it needs does not make an
		// unset variable here a normal, no-op state.
		SecurityTeam: roles("AUTH_SECURITY_TEAM_ROLES"),
		// Unlike the roles above, an unset AUTH_SALES_SOLUTIONS_ROLES,
		// AUTH_WORKNOTE_CREATOR_ROLES, AUTH_COMMENT_UPDATER_ROLES,
		// AUTH_ONBOARDING_LEAD_ROLES, AUTH_PRODUCT_CATALOG_MANAGER_ROLES,
		// AUTH_WSO2_CLOUD_APPROVER_ROLES, AUTH_CS_LEAD_ROLES, AUTH_PRODUCT_TEAM_ROLES or
		// AUTH_PROJECT_STATE_MANAGER_ROLES is a
		// normal, supported state (see this function's own doc comment for why
		// each is), so all of them deliberately bypass the roles() helper
		// to avoid adding themselves to the unset-variable warning below.
		SalesSolutions:        splitComma(os.Getenv("AUTH_SALES_SOLUTIONS_ROLES")),
		WorknoteCreator:       splitComma(os.Getenv("AUTH_WORKNOTE_CREATOR_ROLES")),
		CommentUpdater:        splitComma(os.Getenv("AUTH_COMMENT_UPDATER_ROLES")),
		OnboardingLead:        splitComma(os.Getenv("AUTH_ONBOARDING_LEAD_ROLES")),
		ProductCatalogManager: splitComma(os.Getenv("AUTH_PRODUCT_CATALOG_MANAGER_ROLES")),
		Wso2CloudApprover:     splitComma(os.Getenv("AUTH_WSO2_CLOUD_APPROVER_ROLES")),
		CsLead:                splitComma(os.Getenv("AUTH_CS_LEAD_ROLES")),
		ProductTeam:           splitComma(os.Getenv("AUTH_PRODUCT_TEAM_ROLES")),
		// Unset is normal for this one too: admin already holds the permission.
		ProjectStateManager: splitComma(os.Getenv("AUTH_PROJECT_STATE_MANAGER_ROLES")),
		// Unset is supported too (admin can still approve), so it bypasses roles()
		// and adds no startup warning.
		Approver: splitComma(os.Getenv("AUTH_APPROVER_ROLES")),
	}
	if len(unset) > 0 {
		slog.Warn("access-control role variables are unset, so no token role grants them", "variables", unset)
	}
	return cfg
}

// loadAnnouncementExcludedProjectKeys resolves the "All customer projects"
// announcement audience's mandatory excluded-project-key denylist from its
// configuration form:
//
//	CSM_ANNOUNCEMENT_EXCLUDED_PROJECT_KEYS  A comma-separated list of project
//	                                         keys, whitespace around each
//	                                         entry trimmed. AnnouncementHandler
//	                                         injects this list into every
//	                                         POST /announcements/audience/search
//	                                         call unconditionally — the
//	                                         caller cannot opt out — mirroring
//	                                         the real ServiceNow flow this
//	                                         replaces, whose own "Create
//	                                         announcement for customers" flow
//	                                         hardcodes an equivalent Project
//	                                         Key exclusion with no way for
//	                                         whoever triggers it to opt out.
//
// Unlike directory.DefaultRoles, this deliberately has no committed default:
// project keys are organisation-specific data, not generic platform
// vocabulary, so there is nothing safe to commit — the same reasoning
// CSM_TEAM_REGISTRY's own lack of a default follows. An unset or empty value
// yields no exclusions, so a deployment that has not configured this yet
// still starts and simply excludes nothing extra.
func loadAnnouncementExcludedProjectKeys() []string {
	keys := splitComma(os.Getenv("CSM_ANNOUNCEMENT_EXCLUDED_PROJECT_KEYS"))
	slog.Info("resolved announcement excluded-project-key list", "count", len(keys))
	return keys
}

// loadProductTeamRestrictedProjectTypes resolves the product_team
// role's opt-in write restriction:
//
//	PRODUCT_TEAM_INCIDENT_RESTRICTED_PROJECT_TYPES  A comma-separated list of
//	                                             project subscriptionType
//	                                             values (entity-service's
//	                                             IncidentProjectRef.SubscriptionType,
//	                                             e.g. "managed_cloud_subscription"),
//	                                             whitespace around each entry
//	                                             trimmed. A product_team-only
//	                                             caller (without full
//	                                             PermWrite) is refused
//	                                             POST /incidents/{id}/comments
//	                                             on an incident whose
//	                                             project's subscription type
//	                                             is in this list.
//
// Same no-committed-default reasoning as loadAnnouncementExcludedProjectKeys
// above: even though subscription types are a fixed, known enum (unlike
// project keys), which ones are restricted is still a deployment-specific
// product decision, not something to hardcode. Unset or empty means nobody is
// restricted — the opt-in default, not a lockout.
func loadProductTeamRestrictedProjectTypes() []string {
	types := splitComma(os.Getenv("PRODUCT_TEAM_INCIDENT_RESTRICTED_PROJECT_TYPES"))
	slog.Info("resolved product_team restricted-project-type list", "count", len(types))
	return types
}

// gitInternalsFlag is the env var for the git-internals feature.
const gitInternalsFlag = "GIT_INTERNALS_ENABLED"

// gitInternalsEnabled is the pure parse behind loadGitInternalsEnabled: exactly
// "true" (after trimming whitespace) is on; unset, empty or anything else
// ("TRUE", "1", "yes") is off, like the other cutover flags.
func gitInternalsEnabled(raw string) bool {
	return strings.TrimSpace(raw) == "true"
}

// loadGitInternalsEnabled reads GIT_INTERNALS_ENABLED. Off by default.
func loadGitInternalsEnabled() bool {
	enabled := gitInternalsEnabled(os.Getenv(gitInternalsFlag))
	if enabled {
		slog.Info(gitInternalsFlag + " is on: POST /cases/{id}/github-issues forwards to the entity service's product-work-items endpoint and the product work item routes are registered")
	}
	return enabled
}

// onboardingStatusFlag is the env var gating GET /projects/{id}/onboarding-steps.
const onboardingStatusFlag = "CSM_MIGRATION_ONBOARDING_STATUS_ENABLED"

// loadOnboardingStatusEnabled resolves the customer-onboarding status feature
// flag:
//
//	CSM_MIGRATION_ONBOARDING_STATUS_ENABLED  Exactly "true" (after trimming
//	                                         whitespace) turns the feature on.
//	                                         Off by default — unset, empty, or
//	                                         any other value (including "1",
//	                                         "TRUE", "yes") keeps it dark and
//	                                         changes nothing else in this
//	                                         backend. Deliberately stricter
//	                                         than strconv.ParseBool: every
//	                                         CSM_MIGRATION_* flag is a
//	                                         cutover switch that must not
//	                                         flip on by accident.
func loadOnboardingStatusEnabled() bool {
	enabled := onboardingStatusEnabled(os.Getenv(onboardingStatusFlag))
	if enabled {
		slog.Info(onboardingStatusFlag + " is on: GET /projects/{id}/onboarding-steps is registered")
	}
	return enabled
}

// onboardingStatusEnabled is the pure parse behind loadOnboardingStatusEnabled.
func onboardingStatusEnabled(raw string) bool {
	return !strings.EqualFold(strings.TrimSpace(raw), "false")
}

// mustHTTPSBaseURL validates value via validateHTTPSBaseURL, exiting the process
// with a logged error if it is invalid. Used for upstream services the backend
// authenticates to with an OAuth2 client, whose token and requests must not
// travel in cleartext.
func mustHTTPSBaseURL(key, value string) string {
	if err := validateHTTPSBaseURL(value); err != nil {
		// Deliberately omit the raw value from this log line: it may carry
		// embedded userinfo (e.g. "https://user:pass@host"), which would
		// otherwise write a credential straight into the startup log.
		slog.Error("invalid environment variable", "key", key, "err", err)
		os.Exit(1)
	}
	return value
}

// validateHTTPSBaseURL reports an error unless value parses as a URL with scheme
// "https", a non-empty host, no embedded userinfo (e.g.
// "https://user:pass@host/...", which could indicate a misconfigured or
// spoofed URL), no query and no fragment. A path is allowed, since API paths are
// appended to the base URL and a gateway-hosted service's base normally has one
// (such as "https://host/org/service/v1.0").
func validateHTTPSBaseURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil {
		return fmt.Errorf("not a valid URL: %w", err)
	}
	if parsed.Scheme != "https" {
		return fmt.Errorf("must use the https scheme, got %q", parsed.Scheme)
	}
	if parsed.Hostname() == "" {
		return errors.New("must include a host (e.g. \"https://host/...\")")
	}
	if parsed.User != nil {
		return errors.New("must not contain embedded userinfo (e.g. \"https://user:pass@host/...\")")
	}
	if parsed.RawQuery != "" {
		return errors.New("must not include a query string")
	}
	if parsed.Fragment != "" {
		return errors.New("must not include a fragment")
	}
	return nil
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		slog.Error("required environment variable is not set", "key", key)
		os.Exit(1)
	}
	return v
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// mustPort returns the value of the given environment variable (or def if
// unset) as a bare port number, e.g. "8080" — not an address like ":8080" or
// "localhost:8080". Exits the process if the value isn't a valid TCP port.
func mustPort(key, def string) string {
	v := envOrDefault(key, def)
	port, err := strconv.Atoi(v)
	if err != nil || port < 1 || port > 65535 {
		slog.Error("environment variable must be a plain port number (e.g. \"8080\"), not an address", "key", key, "value", v)
		os.Exit(1)
	}
	return v
}

// loadDotEnv reads a .env file and sets any unset environment variables from it.
// Silently ignored if the file does not exist; logs a warning for any other error.
func loadDotEnv(path string) {
	f, err := os.Open(path) // #nosec G304 -- path is always the hardcoded literal ".env" at the only call site
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("loadDotEnv: failed to open .env file", "err", err)
		}
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		// Strip surrounding quotes from value.
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
	if err := scanner.Err(); err != nil {
		slog.Warn("loadDotEnv: error reading .env file", "err", err)
	}
}

func splitComma(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			result = append(result, t)
		}
	}
	return result
}

// viewerHandlerSet holds every viewer-audience handler -- always constructed
// and always registered. All of them read entity-service through the shared
// customerEntityClient; files (Google Drive) is the only one with an
// upstream of its own, and when that is unconfigured it fails its own calls
// at request time instead of the route not existing at all (see
// loadViewerConfig).
type viewerHandlerSet struct {
	reports        *handler.ReportsHandler
	lookups        *handler.LookupsHandler
	usageMetrics   *handler.UsageMetricsHandler
	files          *handler.FilesHandler
	customerHealth *handler.CustomerHealthHandler
	userInfo       *handler.UserInfoHandler
	accountEsc     *handler.ViewerAccountHandler
}

// viewerConfig holds the environment values behind the viewer-audience
// endpoints' one optional upstream (Google Drive), resolved by
// loadViewerConfig. Everything else those endpoints read comes from
// entity-service via the shared customerEntityClient.
type viewerConfig struct {
	driveClientID     string
	driveClientSecret string
	driveRefreshToken string
}

// loadViewerConfig resolves the viewer-audience endpoints' optional
// upstream configuration. Every value is independently optional (os.Getenv,
// not mustEnv): unset Google Drive credentials leave only GET /files and
// GET /files/search failing at call time, with a normal mapped upstream
// error (mapUpstreamErrorGeneric) rather than the route being a 404 or the
// process refusing to start.
//
// GOOGLE_DRIVE_* carries no SPL_ prefix: Google Drive is just this
// feature's own upstream, so it follows this file's convention of naming a
// service's credentials after the service, not the caller. See .env.example
// for what each variable configures.
func loadViewerConfig() viewerConfig {
	return viewerConfig{
		driveClientID:     os.Getenv("GOOGLE_DRIVE_CLIENT_ID"),
		driveClientSecret: os.Getenv("GOOGLE_DRIVE_CLIENT_SECRET"),
		driveRefreshToken: os.Getenv("GOOGLE_DRIVE_REFRESH_TOKEN"),
	}
}

func parseGoogleChatSpaces(raw string) []notifications.GoogleChatSpace {
	if raw == "" {
		return nil
	}
	var spaces []notifications.GoogleChatSpace
	if err := json.Unmarshal([]byte(raw), &spaces); err != nil {
		slog.Error("failed to parse NOTIFICATIONS_GOOGLE_CHAT_SPACES; Google Chat alerts will be unavailable", "err", err)
		return nil
	}
	return spaces
}
