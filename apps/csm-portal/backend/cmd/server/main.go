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
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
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
	// Handlers used only by one group of routes, built in the order they
	// always were, ahead of the route registration below that takes them.
	storedAttachmentHandler := handler.NewStoredAttachmentHandler(customerEntityClient).
		WithAccessGuard(accessGuard).
		WithRestrictedProductTeamProjectTypes(loadProductTeamRestrictedProjectTypes())
	blobAttachmentHandler := handler.NewBlobAttachmentHandler(customerEntityClient).WithAccessGuard(accessGuard)
	productCatalogHandler := handler.NewProductCatalogHandler(customerEntityClient)
	engagementAllocationHandler := handler.NewEngagementAllocationHandler(customerEntityClient)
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
	pagingReadinessHandler := handler.NewPagingReadinessHandler(customerEntityClient, pagingPhones)
	smeGitIssueAlertsHandler := handler.NewSMEGitIssueAlertsHandler(customerEntityClient)
	callAlertStopHandler := handler.NewCallAlertStopHandler(customerEntityClient)
	rotaAccessHandler := handler.NewRotaAccessHandler(customerEntityClient)
	skillHandler := handler.NewSkillHandler(customerEntityClient)
	rotaReminderSettingsHandler := handler.NewRotaReminderSettingsHandler(customerEntityClient)
	rotaReminderRequestHandler := handler.NewRotaReminderRequestHandler(customerEntityClient)
	caseAlertSettingsHandler := handler.NewCaseAlertSettingsHandler(customerEntityClient)
	abtAlertRulesHandler := handler.NewABTAlertRulesHandler(customerEntityClient)
	standardChangeHandler := handler.NewStandardChangeHandler(customerEntityClient)
	runbookHandler := handler.NewRunbookHandler(customerEntityClient)
	bannerHandler := handler.NewBannerHandler(customerEntityClient)
	approvalHandler := handler.NewApprovalRequestHandler(customerEntityClient, approverEmails)
	slaEngineHandler := handler.NewSLAEngineHandler(customerEntityClient)
	// Route registration, one function per feature area: see routes.go and the
	// routes_*.go files. A new route goes into its feature's file.
	registerCaseRoutes(route, caseHandler, commentHandler)
	registerAttachmentRoutes(route, storedAttachmentHandler, blobAttachmentHandler)
	registerProductWorkItemRoutes(route, gitInternalsOn, customerEntityClient, accessGuard)
	registerDashboardRoutes(route, dashboardHandler, dashboardGenerateHandler, customDashboardHandler)
	registerUpdatesRoutes(route, updatesHandler)
	registerUserRoutes(route, usersHandler)
	registerRoleTeamGroupRoutes(route, referenceHandler, grantableRolesHandler, teamHandler, groupHandler)
	registerCaseEscalationAccessRoutes(route, caseEscalationAccessHandler)
	registerAuditLogRoutes(route, auditLogAdminHandler)
	registerAccountAndProjectRoutes(
		route,
		accountHandler,
		salesforceResyncHandler,
		internalAccountHandler,
		projectHandler,
		registryTokenHandler,
		customerEntityClient,
	)
	registerAnnouncementRoutes(
		route,
		routeAll,
		announcementHandler,
		announcementRequestHandler,
		announcementRegistryHandler,
	)
	registerProductRoutes(route, productHandler, productCatalogHandler)
	registerDeploymentRoutes(route, deploymentHandler)
	registerKnowledgeBaseRoutes(route, kbArticleHandler, kbAdminHandler)
	registerChangeRequestRoutes(route, changeRequestHandler, standardChangeHandler)
	registerServiceCatalogRoutes(
		route,
		itServiceHandler,
		serviceOfferingHandler,
		configurationItemHandler,
		catalogHandler,
	)
	registerReportRoutes(route, mttrReportHandler)
	registerEngagementAllocationRoutes(route, engagementAllocationHandler)
	registerTeamScheduleRoutes(
		route,
		scheduleHandler,
		pagingReadinessHandler,
		smeGitIssueAlertsHandler,
		rotaGenerateHandler,
	)
	registerCallAlertStopRoutes(route, callAlertStopHandler)
	registerRotaAccessRoutes(
		route,
		rotaAccessHandler,
		rotaReminderSettingsHandler,
		rotaReminderRequestHandler,
		caseAlertSettingsHandler,
		abtAlertRulesHandler,
	)
	registerSkillRoutes(route, skillHandler)
	registerRunbookRoutes(route, runbookHandler)
	registerBannerRoutes(route, bannerHandler)
	registerApprovalRoutes(route, approvalHandler)
	registerSLARoutes(route, slaEngineHandler, taskSlaHandler)
	registerTimeCardRoutes(route, timeCardHandler)
	registerProductVulnerabilityRoutes(route, productVulnerabilityHandler)
	registerConversationRoutes(route, conversationHandler)
	registerTaskRoutes(route, taskHandler)
	registerIncidentRoutes(route, incidentHandler, incidentTaskHandler)
	registerAlertRoutes(
		route,
		alertHandler,
		sreAlertHandler,
		alertMuteRuleHandler,
		alertMuteRuleMutedAlertsHandler,
		notificationHandler,
	)
	registerProblemRoutes(route, problemHandler)
	registerOutageRoutes(route, outageHandler)
	registerViewerRoutes(route, viewerHandlers)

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
