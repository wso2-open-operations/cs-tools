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

package server

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/cache"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/holidays"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/scim"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
	integrationservice "github.com/wso2-open-operations/cs-tools/entity-service/internal/servicenow-integration-service"
)

// NewRouter builds the dependency graph (repository → service → handler),
// registers all routes, and wraps the mux with the middleware chain:
// CorrelationID → Recovery → Logger → UserIDToken → Timeout.
//
// It also returns a shutdown function that closes EVERY Kafka producer it
// constructed — the shared-topic publisher and the onboarding-topic one —
// so the caller (server.New, then cmd/api/main.go) releases both. Returning
// one of the publishers instead, as this used to, left the second producer's
// connections open and a buffered project_contact.invited unflushed at exit.
// The function is never nil; with publishing unconfigured it simply has
// nothing to close. It also closes the user cache's Redis client, when one
// was built.
func NewRouter(db *pgxpool.Pool, cfg *config.Config) (http.Handler, func()) {
	// The customer-visibility policy of change requests (CR_STRICT_VISIBILITY_FROM),
	// shared by every repository that reads or writes a change request.
	crVisibility := CRVisibilityFromConfig(cfg)
	if db != nil {
		// Nothing reads the policy without a database (the ServiceNow data source
		// serves change requests itself), so only say which mode this process is in
		// when it matters.
		logCRVisibility(cfg)
	}
	// accessSvc resolves the caller's AccessScope from the validated identity
	// auth.Middleware attaches to every request (see AccessService's own doc
	// comment for the full decision table). Constructed once and shared by
	// every Postgres-backed service that scopes its reads by it. It only takes
	// effect on the Postgres data source: in ServiceNow mode the project/case
	// reads go to ServiceNow itself with the forwarded x-user-id-token, so
	// scoping there is ServiceNow's own (snProjectService/snCaseService hold a
	// pgFallback but do not route GetProjectByID/GetCaseByID through it).
	//
	// Constructed before userSvc (moved up from its original spot further
	// down) specifically so NewUserService can take it directly, gating
	// UpdateUser to internal callers -- see that method's own doc comment.
	accessSvc := service.NewAccessService(repository.NewAccessRepository(db), service.AccessClientConfig{
		M2MClientIDs:                  cfg.M2MClientIDs,
		CSMPortalBackendClientID:      cfg.CSMPortalBackendClientID,
		CSMPortalUserDomain:           cfg.CSMPortalUserDomain,
		CustomerPortalBackendClientID: cfg.CustomerPortalBackendClientID,
	})

	userRepo := repository.NewUserRepository(db)
	userSvc := service.NewUserService(userRepo, accessSvc)

	// The case-volume-trend cache behind POST /cases/volume-trend is a
	// plain per-pod in-memory map -- deliberately not Redis-backed, even
	// though Redis may be configured for the user cache right below. This
	// endpoint's own cache entry is cheap to recompute (one bulk Postgres
	// query for however many days are missing) and read-only/identical for
	// every caller (see service.CaseVolumeTrendCache's own doc comment), so
	// each pod simply computing and caching independently costs nothing
	// worth a shared store's added complexity.
	var volumeTrendCache service.CaseVolumeTrendCache = cache.NewInMemoryCaseVolumeTrendCache()

	// The user cache in front of GET /users/{id} and GET /users/me, on when
	// REDIS_URL or REDIS_ADDR is set (see internal/cache). Postgres-only:
	// those routes are served by the ServiceNow handlers in servicenow mode.
	// userCacheInvalidator stays a nil interface without it -- never a nil
	// *cache.UserCache inside a non-nil one -- so the writers below can test
	// it against nil.
	var userCacheInvalidator service.UserCacheInvalidator
	// productVulnerabilityOptionsCache is likewise a nil interface without Redis.
	var productVulnerabilityOptionsCache service.ProductVulnerabilityOptionsCache
	closeRedis := func() {}
	if db != nil && cfg.HasRedis() {
		rdb, err := cache.NewRedisClient(cfg)
		if err != nil {
			panic("redis client: " + err.Error())
		}
		userCache := cache.NewUserCache(rdb, cfg.UserCacheTTL)
		userSvc = service.NewCachedUserService(userSvc, userCache)
		userCacheInvalidator = userCache
		productVulnerabilityOptionsCache = cache.NewProductVulnerabilityOptionsCache(rdb, cfg.VulnerabilityMetaCacheTTL)
		closeRedis = func() {
			if err := rdb.Close(); err != nil {
				log.Printf("redis: close client: %v", err)
			}
		}
		log.Printf("user cache enabled (ttl %s)", cfg.UserCacheTTL)
	}
	userHandler := handler.NewUserHandler(userSvc)

	var savedFilterViewHandler *handler.SavedFilterViewHandler
	if db != nil {
		savedFilterViewHandler = handler.NewSavedFilterViewHandler(
			service.NewSavedFilterViewService(repository.NewSavedFilterViewRepository(db), userRepo),
		)
	}

	var customDashboardHandler *handler.CustomDashboardHandler
	var customDashboardShareHandler *handler.CustomDashboardShareHandler
	var customDashboardTeamShareHandler *handler.CustomDashboardTeamShareHandler
	var customDashboardLinkHandler *handler.CustomDashboardLinkHandler
	if db != nil {
		customDashboardRepo := repository.NewCustomDashboardRepository(db)
		customDashboardHandler = handler.NewCustomDashboardHandler(
			service.NewCustomDashboardService(customDashboardRepo, userRepo),
		)
		customDashboardShareHandler = handler.NewCustomDashboardShareHandler(
			service.NewCustomDashboardShareService(repository.NewCustomDashboardShareRepository(db), customDashboardRepo, userRepo),
		)
		customDashboardTeamShareHandler = handler.NewCustomDashboardTeamShareHandler(
			service.NewCustomDashboardTeamShareService(repository.NewCustomDashboardTeamShareRepository(db), customDashboardRepo, userRepo),
		)
		customDashboardLinkHandler = handler.NewCustomDashboardLinkHandler(
			service.NewCustomDashboardLinkService(repository.NewCustomDashboardLinkRepository(db), userRepo),
		)
	}

	// event_publish_failures, sla_clocks, scheduled_task_run, and
	// alert_incident_mapping have no ServiceNow equivalent. They are
	// Postgres-backed and registered only when a pool is available
	// (db.NewPoolIfNeeded returns nil for DATA_SOURCE=servicenow so local
	// SN-mode startups are not blocked). Gate the whole chain on db != nil:
	// nil handler means the routes below are never registered, and nil
	// service means EventPublisherService records nothing rather than
	// dereferencing a nil pool.
	var eventPublishFailureSvc service.EventPublishFailureService
	var eventPublishFailureHandler *handler.EventPublishFailureHandler
	if db != nil {
		eventPublishFailureSvc = service.NewEventPublishFailureService(repository.NewEventPublishFailureRepository(db))
		eventPublishFailureHandler = handler.NewEventPublishFailureHandler(eventPublishFailureSvc)
	}

	// EventPublisherService is optional, like every ServiceNow-only
	// dependency below — gated on EventHubBroker rather than cfg.DataSource,
	// since publishing is a distinct concern from which backend serves reads
	// (see config.Config.EventHubBroker's doc comment). Also gated on
	// EventPublishingEnabled, a separate safe-by-default kill switch: Event
	// Hub can be fully configured and this still stays nil until that's
	// explicitly turned on. nil when unset; every caller (snCaseService,
	// snIncidentService) already handles that. eventPublishFailureSvc is
	// nil without a pool; Publish then skips durable recording.
	var eventPublisher service.EventPublisherService
	if cfg.EventHubBroker != "" && cfg.EventPublishingEnabled {
		eventPublisher = service.NewEventPublisherService(
			eventbus.NewProducer(eventbus.Config{
				Broker:           cfg.EventHubBroker,
				ConnectionString: cfg.EventHubConnectionString,
				Topic:            cfg.EventHubTopic,
				// incident.created (and every case event) is published inside the request or the alert processor's
				// decision; kafka-go's default would hold each one for a second.
				BatchTimeout: eventbus.PromptBatchTimeout,
			}),
			eventPublishFailureSvc,
		)
	}

	// Onboarding events go to their own topic, not the shared one, so a
	// case-event backlog cannot delay an invitation and the onboarding
	// dead-letter queue can be watched separately. Same broker, same
	// credentials, same failure recording -- only the topic differs. nil
	// under exactly the same conditions as eventPublisher above, and the
	// membership ingest already treats a nil publisher as "write the rows,
	// send nothing".
	var projectEventPublisher service.EventPublisherService
	if cfg.EventHubBroker != "" && cfg.EventPublishingEnabled {
		projectEventPublisher = service.NewEventPublisherService(
			eventbus.NewProducer(eventbus.Config{
				Broker:           cfg.EventHubBroker,
				ConnectionString: cfg.EventHubConnectionString,
				Topic:            cfg.ProjectEventHubTopic,
			}),
			eventPublishFailureSvc,
		)
	}

	// Incident events go to their own topic when IncidentEventHubTopic is set
	// (incidents are SRE work; case-events keeps the customer cases), and to
	// the shared one otherwise -- the same publisher as eventPublisher then.
	// Every incident.* event uses this one, so an incident's stop signals
	// always travel on the topic its trigger did.
	incidentEventPublisher := eventPublisher
	if cfg.EventHubBroker != "" && cfg.EventPublishingEnabled &&
		cfg.IncidentEventHubTopic != "" && cfg.IncidentEventHubTopic != cfg.EventHubTopic {
		incidentEventPublisher = service.NewEventPublisherService(
			eventbus.NewProducer(eventbus.Config{
				Broker:           cfg.EventHubBroker,
				ConnectionString: cfg.EventHubConnectionString,
				Topic:            cfg.IncidentEventHubTopic,
				BatchTimeout:     eventbus.PromptBatchTimeout,
			}),
			eventPublishFailureSvc,
		)
		slog.Info("incident events have their own topic", "topic", cfg.IncidentEventHubTopic)
	}

	// sla-status reads the "sla" table directly (ServiceNow's own SLA data,
	// synced in) — no ServiceNow equivalent of its own, gated on the pool for
	// the same reason as event_publish_failures above. Replaces the old
	// sla_clocks table entirely; see domain.SLAStatus's own doc comment.
	var slaStatusHandler *handler.SLAStatusHandler
	if db != nil {
		slaStatusRepo := repository.NewSLAStatusRepository(repository.NewScoped(db))
		slaStatusHandler = handler.NewSLAStatusHandler(service.NewSLAStatusService(slaStatusRepo, accessSvc, cfg.CSMPortalBackendClientID, eventPublisher))
	}

	// scheduled_task_run has no ServiceNow equivalent either — same
	// reasoning as sla_clocks/event_publish_failures above. Backs
	// operations/csm-scheduled-tasks; see that component's own CLAUDE.md
	// and this service's CLAUDE.md ("Scheduled task runs").
	// The GitHub change-request sync needs a pool (the repository mapping and
	// the delivery log are tables) and its own switch. Gated on both, so the
	// webhook endpoint is not registered merely because a database exists --
	// it authenticates by HMAC rather than by bearer token, and an endpoint
	// that mutates change requests should appear only when asked for.
	var githubDeliveryHandler *handler.GithubDeliveryHandler
	var githubServiceRequestHandler *handler.GithubServiceRequestHandler

	// Assigned inside the GitHub-integration block below and read further down,
	// where activeCaseSvc finally exists, to build the native issue-filing
	// service. Both halves of the sync then share one client and one mapping
	// table.
	var (
		githubSyncRepo repository.GithubSyncRepository
		githubClient   *github.Router
		githubLabelSet service.GithubLabels
		// githubSync is the issue sync, kept for the SR automation set up
		// further down (WithGithubSRNotices).
		githubSync service.GithubSyncService
	)
	var scheduledTaskRunHandler *handler.ScheduledTaskRunHandler
	var worklogReportHandler *handler.WorklogReportHandler
	var queryHourHandler *handler.QueryHourHandler
	// queryHourSvc is also what refreshes a project's hours when a time card
	// is approved or rejected (nil without a database).
	var queryHourSvc service.QueryHourService
	if db != nil {
		// Query-hour utilisation. No table of its own: the entitlement
		// comes from the Salesforce mirror, the consumption from time
		// cards, and the result is written back to columns that already
		// exist -- sf_opportunity.query_hour_state and project's three
		// duration fields.
		queryHourSvc = service.NewQueryHourService(
			repository.NewQueryHourRepository(repository.NewScoped(db)),
			cfg.QueryHourInternalEmailDomain)
		queryHourHandler = handler.NewQueryHourHandler(queryHourSvc)
		scheduledTaskRunHandler = handler.NewScheduledTaskRunHandler(service.NewScheduledTaskRunService(repository.NewScheduledTaskRunRepository(db)))
		// Which teams the CS Worklogs reports cover is deployment
		// configuration, not a constant: the default is the CRE
		// delivery teams, which is what the delivered mails show, but
		// type 'cre' also catches approval and review teams nobody
		// wants in a report, and teams come and go.
		worklogReportHandler = handler.NewWorklogReportHandler(
			service.NewWorklogReportService(
				repository.NewWorklogReportRepository(repository.NewScoped(db)),
				cfg.WorklogReportTeamTypes, cfg.WorklogReportExcludedTeamKeys))
		if cfg.HasGithubIntegration() {
			githubLabels, labelErr := service.NewGithubLabels(service.GithubLabelOverrides{
				TypeIncident:       cfg.GithubLabelTypeIncident,
				TypeServiceRequest: cfg.GithubLabelTypeServiceRequest,
				Class:              cfg.GithubLabelsClass,
				StatusAssigned:     cfg.GithubLabelStatusAssigned,
			})
			if labelErr != nil {
				// A label override that does not parse would leave the sync
				// silently recognising nothing -- the exact failure that took
				// ServiceNow's integration down. Refuse to start instead.
				log.Fatalf("invalid GitHub label configuration: %v", labelErr)
			}
			// The outbound worker is started by cmd/api, which owns process
			// lifetime; routes.go only builds what the HTTP surface needs.
			githubSyncRepo = repository.NewGithubSyncRepository(repository.NewScoped(db))
			// Per repository: GITHUB_REPO_TOKENS, then GITHUB_TOKEN. Validated at
			// startup (Config.Validate); checked again here so a bad value can
			// never silently leave the sync with no token.
			repoTokens, tokErr := github.ParseRepoTokens(cfg.GithubRepoTokens)
			if tokErr != nil {
				log.Fatalf("invalid GitHub tokens: %v", tokErr)
			}
			githubClient = github.NewRouter(github.Config{BaseURL: cfg.GithubBaseURL}, cfg.GithubToken, repoTokens)
			githubLabelSet = githubLabels
			githubSyncSvc := service.NewGithubSyncServiceWriting(
				githubSyncRepo,
				repository.NewGithubMutationRepository(repository.NewScoped(db)),
				githubClient,
				cfg.GithubIntegrationLogin,
				githubLabels,
			)
			// Each repository declares its own account and project in a file
			// it carries; account_github_repo is the fallback for one that
			// does not.
			githubSyncSvc = service.WithGithubRepoConfig(githubSyncSvc, githubClient, cfg.GithubRepoConfigPath)
			githubSync = githubSyncSvc
			githubDeliveryHandler = handler.NewGithubDeliveryHandler(githubSyncSvc, cfg.M2MClientIDs)
			githubServiceRequestHandler = handler.NewGithubServiceRequestHandler(githubSyncSvc, cfg.M2MClientIDs)
		}
	}

	// alert_incident_mapping has no ServiceNow equivalent either — same
	// reasoning as sla_clocks/scheduled_task_run/event_publish_failures above,
	// gated the same way: nil db means nil handler means the routes below are
	// never registered, rather than panicking on a nil pool.
	var alertIncidentMappingHandler *handler.AlertIncidentMappingHandler
	if db != nil {
		alertIncidentMappingRepo := repository.NewAlertIncidentMappingRepository(db)
		alertIncidentMappingHandler = handler.NewAlertIncidentMappingHandler(service.NewAlertIncidentMappingService(alertIncidentMappingRepo))
	}

	// pending_verification has no ServiceNow equivalent either — same
	// reasoning as sla_clocks/scheduled_task_run/event_publish_failures/
	// alert_incident_mapping above, gated the same way: nil db means nil
	// handler means the routes below are never registered, rather than
	// panicking on a nil pool.
	var pendingVerificationHandler *handler.PendingVerificationHandler
	if db != nil {
		pendingVerificationRepo := repository.NewPendingVerificationRepository(repository.NewScoped(db))
		pendingVerificationHandler = handler.NewPendingVerificationHandler(service.NewPendingVerificationService(pendingVerificationRepo, accessSvc))
	}

	// announcement_requests has no ServiceNow equivalent either — same
	// reasoning as sla_clocks/scheduled_task_run/alert_incident_mapping
	// above, gated the same way: nil db means nil handler means the routes
	// below are never registered, rather than panicking on a nil pool.
	// Constructed further below (once activeCaseSvc exists), not here —
	// AutoPublish needs it for its own in-process case-creation fan-out.
	var announcementRequestHandler *handler.AnnouncementRequestHandler
	// Team Schedule is portal-native, like announcement_requests: it exists
	// only in Postgres, so its routes are registered only when a pool is
	// configured.
	var scheduleHandler *handler.ScheduleHandler
	// The Team Schedule's public holidays (migration 0283): the roster reads
	// the stored copy; a daily refresh fills it from the calendar-events and
	// employee services when those connections are configured.
	var publicHolidayHandler *handler.PublicHolidayHandler
	// Working on a public holiday (CRE, migration 0283): the Public holiday
	// tags, the teams' confirmations and the reminders.
	var holidayAvailabilityHandler *handler.HolidayAvailabilityHandler
	// Customer engagement allocations for the CSM Allocations page: Postgres-only,
	// internal staff only.
	var engagementAllocationViewHandler *handler.EngagementAllocationViewHandler
	// The SaaS SRE rota's "Generate month" action. Postgres-only, like the
	// rest of the Team Schedule.
	var rotaGenerateHandler *handler.RotaGenerateHandler
	var rotaAccessHandler *handler.RotaAccessHandler
	// Who may de-escalate any case; set once the database is available.
	var caseEscalationAccessHandler *handler.CaseEscalationAccessHandler
	var scheduleReminderHandler *handler.ScheduleReminderHandler
	var rotaReminderSettingsHandler *handler.RotaReminderSettingsHandler
	var rotaReminderRequestHandler *handler.RotaReminderRequestHandler
	var teamMemberHandler *handler.TeamMemberHandler
	// Skills: the catalogue and each engineer's profile. Postgres-only.
	var skillHandler *handler.SkillHandler
	var pagingChainHandler *handler.PagingChainHandler
	var caseAlertSettingsHandler *handler.CaseAlertSettingsHandler
	var migrationCaseReportHandler *handler.MigrationCaseReportHandler
	var deprecatedProductUsageReportHandler *handler.DeprecatedProductUsageReportHandler
	var longOpenCaseReportHandler *handler.LongOpenCaseReportHandler
	var mttrReportHandler *handler.MTTRReportHandler
	var runbookHandler *handler.RunbookHandler
	var wso2CloudRequestHandler *handler.WSO2CloudRequestHandler
	var wso2CloudMAUHandler *handler.WSO2CloudMAUHandler
	// standardChangeHandler serves the standard change catalogue and its proposals
	// (migration 0252); Postgres only. standardChangeRepo is also what the change
	// request create and PATCH use to apply a template.
	var standardChangeHandler *handler.StandardChangeHandler
	var standardChangeRepo repository.StandardChangeRepository
	var portalBannerHandler *handler.PortalBannerHandler
	var productCatalogHandler *handler.ProductCatalogHandler
	var productRegressionReportHandler *handler.ProductRegressionReportHandler
	var eolProductUsageReportHandler *handler.EolProductUsageReportHandler
	var slaBreachReportHandler *handler.SLABreachReportHandler
	// runbookRepo stays a nil interface without a pool, so no incident service gets a catalog.
	var runbookRepo repository.RunbookRepository

	// Customer-health risk tracking (migration 0219) has no upstream
	// equivalent either -- it replaces a standalone MySQL database
	// apps/csm-portal/backend's own internal/risk package used to own. Gated
	// on db != nil like every other Postgres-only handler here.
	var customerHealthHandler *handler.CustomerHealthHandler

	accountRepo := repository.NewAccountRepository(repository.NewScoped(db))
	accountHandler := handler.NewAccountHandler(service.NewAccountService(accountRepo, accessSvc))

	// teamHandler has no ServiceNow-backed counterpart to switch on — see
	// TeamService's own doc comment for why this is a new capability, not a
	// migrated one. Still gated on db != nil like every other Postgres-only
	// handler above: NewPoolIfNeeded returns a nil pool for
	// DATA_SOURCE=servicenow, and TeamRepository's queries would nil-pointer
	// on the first request rather than being unregistered like the rest.
	var teamHandler *handler.TeamHandler
	if db != nil {
		teamRepo := repository.NewTeamRepository(db)
		teamHandler = handler.NewTeamHandler(service.NewTeamService(teamRepo, accessSvc))
	}

	// groupDetailHandler (GET /groups/{id}: one group and its members, opened
	// from an approval stage's assignment group) is Postgres-only for the same
	// reason as teamHandler above, and gated on db != nil the same way.
	var groupDetailHandler *handler.GroupDetailHandler
	if db != nil {
		groupDetailHandler = handler.NewGroupDetailHandler(
			service.NewGroupDetailService(repository.NewGroupDetailRepository(db), accessSvc))
	}

	if db != nil {
		customerHealthHandler = handler.NewCustomerHealthHandler(
			service.NewCustomerHealthService(repository.NewCustomerHealthRepository(db), userRepo))
	}

	// Constructed before the Salesforce ingest below, which needs it for the
	// dual-write project-id lookup.
	// Also constructed for DataSourcePostgresServiceNowDualWrite: that mode's
	// active services stay Postgres-backed (see the case wiring below), but
	// its best-effort ServiceNow mirror writes still need this client. Also
	// constructed when SLADataSource is servicenow, independent of
	// DataSource: a plain DataSourcePostgres deployment that points SLA
	// reads at ServiceNow still needs this client for the task-SLA and
	// case-search-SLA-filter wiring below. config.Validate requires the same
	// four credentials in every one of these cases.
	var serviceNowIntegrationServiceClient *integrationservice.Client
	if cfg.DataSource == config.DataSourceServiceNow || cfg.DataSource == config.DataSourcePostgresServiceNowDualWrite || cfg.SLADataSource == config.SLADataSourceServiceNow {
		serviceNowIntegrationServiceClient = integrationservice.New(cfg.ServiceNowIntegrationServiceBaseURL, integrationservice.ClientCredentialsConfig{
			TokenURL:     cfg.ServiceNowIntegrationServiceTokenURL,
			ClientID:     cfg.ServiceNowIntegrationServiceClientID,
			ClientSecret: cfg.ServiceNowIntegrationServiceClientSecret,
			Scopes:       cfg.ServiceNowIntegrationServiceScopes,
		}, cfg.UpstreamClientTimeout)
	}

	var salesforceEventHandler *handler.SalesforceEventHandler
	// salesforcePartnerHandler is set when the partner refresh is on.
	var salesforcePartnerHandler *handler.SalesforcePartnerHandler
	// salesforceResyncHandler is set when the Salesforce ingest is wired: the
	// admin resync compares and overwrites through those same ingests, so a
	// component whose ingest flag is off reports "skipped".
	var salesforceResyncHandler *handler.SalesforceResyncHandler
	// salesforceAccountRefreshHandler is set when the Account ingest is on.
	var salesforceAccountRefreshHandler *handler.SalesforceAccountRefreshHandler
	// membershipRegistrationHandler and projectContactSyncHandler both need
	// the very same membership-ingest-enabled SalesforceEventService this
	// block builds, so all three are wired together rather than side by side.
	var membershipIngestSvc service.SalesforceEventService
	// resyncIngestSvc is the ingest service the admin resync runs through.
	var resyncIngestSvc service.SalesforceEventService
	var salesEntityClient *salesentity.Client
	// ingestRetryCtx stops the Salesforce ingest retry worker; closePublishers
	// (returned to cmd/api/main.go) cancels it on shutdown and waits on
	// ingestRetryWG for it to return. A worker that was never started leaves
	// the WaitGroup at zero, so the wait returns at once.
	ingestRetryCtx, stopIngestRetry := context.WithCancel(context.Background())
	var ingestRetryWG sync.WaitGroup
	// The SRE alert pipeline (alert_pipeline.go), in hybrid and v2; closePublishers stops it first.
	stopAlertPipeline := func() {}

	// snWritebackDispatcher is the single shared SNWritebackDispatcher for
	// every DATA_SOURCE=postgres-servicenow-dual-write best-effort mirror
	// write (see SNWritebackDispatcher's own doc comment) -- one dispatcher,
	// one small worker pool, reused by every entity's mirror rather than each
	// constructing its own: the ACP reopen and project (immediately below),
	// and case, call_request, time_card, comment, change_request, and case
	// tags/watch list (all further below, riding on the case dispatch). nil
	// in every other mode. Built here, ahead of the Salesforce event wiring,
	// because the ACP reopen mirrors through it too.
	var snWritebackDispatcher *service.SNWritebackDispatcher
	if db != nil && cfg.DataSource == config.DataSourcePostgresServiceNowDualWrite {
		snWritebackDispatcher = service.NewSNWritebackDispatcher(repository.NewSNWritebackFailureRepository(db))
	}
	// acpReopenCheckHandler serves the daily ACP reopen check; set when the
	// reopen check is on.
	var acpReopenCheckHandler *handler.ACPReopenCheckHandler
	// PostgresAuthoritative, not DATA_SOURCE=postgres alone: the dual-write
	// mode serves memberships from PostgreSQL too, and memberships reach
	// ServiceNow from Salesforce directly, so nothing here needs its mirror.
	if db != nil && cfg.PostgresAuthoritative() && cfg.SalesEntityConfigured() {
		salesEntityClient = salesentity.New(cfg.SalesEntityBaseURL, salesentity.ClientCredentialsConfig{
			TokenURL:     cfg.SalesEntityTokenURL,
			ClientID:     cfg.SalesEntityClientID,
			ClientSecret: cfg.SalesEntityClientSecret,
			Scopes:       cfg.SalesEntityScopes,
		})
		// A nil account repository turns the Account branch off: its envelopes
		// are acknowledged and ignored (see CSMMigrationSalesforceAccountIngestEnabled).
		var accountIngestRepo repository.AccountRepository
		if cfg.CSMMigrationSalesforceAccountIngestEnabled {
			accountIngestRepo = accountRepo
		}
		// Owners is left at its zero value (disabled) when the SCIM
		// connection is not configured: lookupOwner then keeps writing NULL
		// and warning for an account person reference with no matching CSM
		// user, exactly as it did before this was added.
		var owners service.OwnerProvisioning
		if cfg.SCIMConfigured() {
			owners = service.OwnerProvisioning{
				SCIM: scim.New(cfg.SCIMBaseURL, scim.ClientCredentialsConfig{
					TokenURL:     cfg.SCIMTokenURL,
					ClientID:     cfg.SCIMClientID,
					ClientSecret: cfg.SCIMClientSecret,
					Scopes:       cfg.SCIMScopes,
				}),
				Users: userRepo,
			}
		}
		// The shared ingest support is flag-independent: the full account
		// repository serves EnsureAccount's read even while the Account
		// branch (the write side) is off, and the salesforce_ingest_state
		// ledger is where every non-membership family records its version.
		projectIngestRepo := repository.NewSalesforceProjectRepository(repository.NewScoped(db))
		ingestSupport := service.SalesforceIngestSupport{
			Accounts: accountRepo,
			States:   repository.NewSalesforceIngestStateRepository(db),
			Projects: projectIngestRepo,
			Owners:   owners,
		}
		// The Account refresh (the primary partner backfill) writes accounts
		// with the duplicate guard off, so it exists only while the Account
		// ingest is on; it needs none of the other families.
		if accountIngestRepo != nil {
			base := service.NewSalesforceEventService(accountIngestRepo, salesEntityClient, ingestSupport)
			if refresher, ok := base.(service.AccountRefresher); ok {
				salesforceAccountRefreshHandler = handler.NewSalesforceAccountRefreshHandler(service.NewAccountRefreshService(refresher, accessSvc))
			}
		}
		// The Project branch is update-only unless its insert switch is on
		// too (csm-sync-service still inserts project rows until cutover).
		withProjectIngest := func(svc service.SalesforceEventService) service.SalesforceEventService {
			if !cfg.CSMMigrationSalesforceProjectIngestEnabled {
				return svc
			}
			// Under dual-write the backing system keeps its own copy of every
			// project, so a project the ingest inserts takes the id that
			// system already uses. The datasource is the only switch; plain
			// postgres leaves the resolver nil (random id, no call). A nil
			// client here would silently insert random ids, so it is fatal.
			var projectIDResolver service.ProjectIDResolver
			if cfg.DataSource == config.DataSourcePostgresServiceNowDualWrite {
				if serviceNowIntegrationServiceClient == nil {
					panic("salesforce: dual-write project ingest needs the ServiceNow integration client")
				}
				projectIDResolver = service.NewServiceNowProjectIDResolver(serviceNowIntegrationServiceClient)
			}
			return service.WithProjectIngest(svc, service.ProjectIngest{
				Projects:      projectIngestRepo,
				SalesEntity:   salesEntityClient,
				InsertEnabled: cfg.CSMMigrationSalesforceProjectInsertEnabled,
				IDResolver:    projectIDResolver,
			})
		}
		// The Opportunity branch (sf_opportunity + derived line items) and
		// the Project branch are attached to whichever service variant is
		// built below; off, the envelopes are acknowledged and ignored.
		withOpportunityIngest := func(svc service.SalesforceEventService) service.SalesforceEventService {
			svc = withProjectIngest(svc)
			if !cfg.CSMMigrationSalesforceOpportunityIngestEnabled {
				return svc
			}
			svc = service.WithOpportunityIngest(svc, service.OpportunityIngest{
				Opportunities: repository.NewSalesforceOpportunityRepository(db),
				SalesEntity:   salesEntityClient,
			})
			// Linked_Opportunity__c belongs to the Opportunity family.
			svc = service.WithLinkedOpportunityIngest(svc, service.LinkedOpportunityIngest{
				Links:       repository.NewSalesforceOpportunityLinkRepository(db),
				SalesEntity: salesEntityClient,
			})
			// Invoice__c events ride on the same flag: an invoice needs its
			// opportunity, which the Opportunity branch ingests inline.
			opportunityLookup := repository.NewSalesforceOpportunityLookup(db)
			svc = service.WithInvoiceIngest(svc, service.InvoiceIngest{
				Invoices:      repository.NewSalesforceInvoiceRepository(db),
				Opportunities: opportunityLookup,
				SalesEntity:   salesEntityClient,
			})
			// So do standalone OpportunityLineItem events.
			return service.WithOpportunityLineItemIngest(svc, service.OpportunityLineItemIngest{
				LineItems:     repository.NewSalesforceOpportunityLineItemRepository(db),
				Opportunities: opportunityLookup,
				SalesEntity:   salesEntityClient,
			})
		}
		// The partner-link refresh is attached the same way; off, nothing
		// refreshes partners and the internal route is not registered.
		withPartnerIngest := func(svc service.SalesforceEventService) service.SalesforceEventService {
			if !cfg.CSMMigrationSalesforcePartnerIngestEnabled {
				return svc
			}
			svc = service.WithPartnerIngest(svc, service.PartnerIngest{
				Partners:    repository.NewAccountPartnerWriteRepository(db),
				SalesEntity: salesEntityClient,
			})
			if refresher, ok := svc.(service.PartnerRefresher); ok {
				salesforcePartnerHandler = handler.NewSalesforcePartnerHandler(service.NewPartnerRefreshService(refresher, accessSvc))
			}
			return svc
		}
		// The ACP reopen check runs after Project__c and Invoice__c events,
		// independent of the ingest flags (it reads Salesforce itself). Off
		// unless CSM_ACP_REOPEN_ENABLED=true; dry run unless
		// CSM_ACP_REOPEN_DRY_RUN=false. Its "Back to Open state" email goes
		// out as project.reactivated on the project topic.
		withACPReopen := func(svc service.SalesforceEventService) service.SalesforceEventService {
			if !cfg.ACPReopenEnabled {
				return svc
			}
			slog.Info("acp reopen check enabled",
				"dryRun", cfg.ACPReopenDryRun, "testProjectOnly", cfg.ACPReopenTestProjectSfID != "",
				"publishes", projectEventPublisher != nil, "mirrors", snWritebackDispatcher != nil)
			if !cfg.ACPReopenDryRun {
				// This service cannot see the other half of the pair: say it
				// at every start, where the deployment is checked.
				slog.Warn("acp reopen check is live: the daily check (ACP_REOPEN_CHECK_ENABLED=true in csm-scheduled-tasks) must be on too; " +
					"without it a reopen that fails past Service Bus's redeliveries is never retried, and a project set back to Open by hand is never finished")
			}
			reopen := service.ACPReopen{
				Projects:        repository.NewACPReopenRepository(repository.NewScoped(db)),
				SalesEntity:     salesEntityClient,
				Notify:          projectEventPublisher != nil,
				DryRun:          cfg.ACPReopenDryRun,
				TestProjectSfID: cfg.ACPReopenTestProjectSfID,
				InternalDomains: cfg.ACPInternalEmailDomains,
			}
			// Dual-write: copy each reopen to the previous system, as PATCH
			// /projects/{id} copies ACP's suspension.
			if snWritebackDispatcher != nil && serviceNowIntegrationServiceClient != nil {
				mirror := service.NewServiceNowProjectUpdateService(serviceNowIntegrationServiceClient)
				reopen.Mirror = func(ctx context.Context, projectID string, req domain.ProjectUpdateRequest) {
					snWritebackDispatcher.Dispatch(ctx, "project", projectID, "update", req, func(writeCtx context.Context) error {
						_, err := mirror.UpdateProject(writeCtx, projectID, req)
						return err
					})
				}
			}
			acpReopenCheckHandler = handler.NewACPReopenCheckHandler(&reopen)
			// The queued "Back to Open state" notices are published from
			// event_outbox, retried until Event Hub takes them. Stopped with
			// the ingest retry worker, before the producers close.
			if projectEventPublisher != nil {
				drainer := service.NewProjectReactivationDrainer(repository.NewACPReactivationOutbox(repository.NewScoped(db)),
					projectEventPublisher, cfg.ACPReactivationPollInterval, service.ProjectReactivationMaxAttempts)
				ingestRetryWG.Add(1)
				go func() {
					defer ingestRetryWG.Done()
					drainer.Run(repository.WithSystemIdentity(ingestRetryCtx))
				}()
			}
			return service.WithACPReopen(svc, reopen)
		}
		if cfg.CSMMigrationSalesforceMembershipIngestEnabled {
			// The membership branch (Project_Contact__c / Contact envelopes)
			// writes user/account_contact/project_contact rows and the
			// DATABASE onboarding step, and publishes project_contact.invited
			// when eventPublisher is configured (nil is a no-op there). Its
			// Contact writer writes a contact's user/account_contact rows
			// even without a membership, recording the ledger.
			stepRepo := repository.NewOnboardingStepRepository(db)
			membershipIngestSvc = service.NewSalesforceEventServiceWithMembershipIngest(
				accountIngestRepo, salesEntityClient, ingestSupport, service.MembershipIngest{
					Memberships: repository.NewProjectMembershipRepository(repository.NewScoped(db)),
					Steps:       stepRepo,
					SalesEntity: salesEntityClient,
					Contacts:    repository.NewSalesforceContactRepository(db),
					Publisher:   projectEventPublisher,
					UserCache:   userCacheInvalidator,
				})
			membershipIngestSvc = withACPReopen(withPartnerIngest(withOpportunityIngest(membershipIngestSvc)))
			salesforceEventHandler = handler.NewSalesforceEventHandler(membershipIngestSvc)
			resyncIngestSvc = membershipIngestSvc

			// The delayed-retry job re-runs memberships whose project or
			// account was not in CSM when their event arrived. It lives here
			// rather than in cmd/api/main.go because it needs this very
			// service (with its publisher, so a re-run invitation is still
			// announced) and only makes sense when the membership ingest is
			// on. SALESFORCE_INGEST_RETRY_INTERVAL=0 turns it off.
			if cfg.SalesforceIngestRetryInterval > 0 {
				retrier, ok := membershipIngestSvc.(service.MembershipReingester)
				if !ok {
					panic("salesforce: membership ingest service does not implement MembershipReingester")
				}
				retryWorker := service.NewSalesforceIngestRetryWorker(stepRepo, retrier, ingestSupport.States, cfg.SalesforceIngestRetryInterval)
				if opp, ok := membershipIngestSvc.(service.OpportunityReingester); ok && cfg.CSMMigrationSalesforceOpportunityIngestEnabled {
					retryWorker.EntityRetriers[domain.SalesforceIngestEntityOpportunity] = opp.RetryOpportunityIngest
				}
				if link, ok := membershipIngestSvc.(service.LinkedOpportunityReingester); ok && cfg.CSMMigrationSalesforceOpportunityIngestEnabled {
					retryWorker.EntityRetriers[domain.SalesforceIngestEntityLinkedOpportunity] = link.RetryLinkedOpportunityIngest
				}
				if project, ok := membershipIngestSvc.(service.ProjectReingester); ok && cfg.CSMMigrationSalesforceProjectIngestEnabled {
					retryWorker.EntityRetriers[domain.SalesforceIngestEntityProject] = project.RetryProjectIngest
				}
				if inv, ok := membershipIngestSvc.(service.InvoiceReingester); ok && cfg.CSMMigrationSalesforceOpportunityIngestEnabled {
					retryWorker.EntityRetriers[domain.SalesforceIngestEntityInvoice] = inv.RetryInvoiceIngest
				}
				if li, ok := membershipIngestSvc.(service.OpportunityLineItemReingester); ok && cfg.CSMMigrationSalesforceOpportunityIngestEnabled {
					retryWorker.EntityRetriers[domain.SalesforceIngestEntityOpportunityLineItem] = li.RetryOpportunityLineItemIngest
				}
				if partners, ok := membershipIngestSvc.(service.PartnerReingester); ok && cfg.CSMMigrationSalesforcePartnerIngestEnabled {
					retryWorker.EntityRetriers[domain.SalesforceIngestEntityAccountPartners] = partners.RetryPartnerRefresh
				}
				// The Contact writer runs under the membership ingest, which is
				// on whenever this job runs, so its retrier needs no extra flag.
				if contact, ok := membershipIngestSvc.(service.ContactReingester); ok {
					retryWorker.EntityRetriers[domain.SalesforceIngestEntityContact] = contact.RetryContactIngest
				}
				ingestRetryWG.Add(1)
				go func() {
					defer ingestRetryWG.Done()
					retryWorker.Run(ingestRetryCtx)
				}()
				log.Printf("salesforce ingest retry worker enabled (every %s)", cfg.SalesforceIngestRetryInterval)
			}
		} else {
			resyncIngestSvc = withACPReopen(withPartnerIngest(withOpportunityIngest(service.NewSalesforceEventService(accountIngestRepo, salesEntityClient, ingestSupport))))
			salesforceEventHandler = handler.NewSalesforceEventHandler(resyncIngestSvc)
		}
		// The admin resync (POST /salesforce/resync/preview and /apply). It
		// is admin-only (AUTH_ADMIN_ROLES) and adds no flag of its own: each
		// component runs only when its ingest is on.
		resyncSvc, err := service.NewSalesforceResyncService(resyncIngestSvc, salesEntityClient,
			repository.NewSalesforceResyncReadRepository(repository.NewScoped(db)), accessSvc, cfg.AuthAdminRoles)
		if err != nil {
			panic("salesforce: " + err.Error())
		}
		salesforceResyncHandler = handler.NewSalesforceResyncHandler(resyncSvc)
	} else if cfg.ACPReopenEnabled {
		// The reopen check is wired only inside the block above, so without its
		// prerequisites the flag would otherwise be ignored without a word.
		log.Printf("CSM_ACP_REOPEN_ENABLED is set but the ACP reopen check needs a database, a Postgres-authoritative DATA_SOURCE and the SALES_ENTITY_* client; it stays off")
	}

	// POST /users/me/memberships/register (H-0 of the customer onboarding flow).
	// Postgres-only, and off unless CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED is
	// exactly "true": with the flag off the route is not registered at all, so
	// it 404s and nothing on this path can write to Salesforce. It also needs
	// what it depends on to exist — the SALES_ENTITY_* client for the two
	// PATCHes, and the membership-ingest service to re-ingest each flipped
	// membership — so CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED being off leaves
	// this 404 too, rather than flipping Salesforce with no matching database
	// write.
	var membershipRegistrationHandler *handler.MembershipRegistrationHandler
	if db != nil && cfg.CSMMigrationMembershipRegistrationEnabled && salesEntityClient != nil && membershipIngestSvc != nil {
		membershipRegistrationHandler = handler.NewMembershipRegistrationHandler(service.NewMembershipRegistrationService(
			repository.NewMembershipRegistrationRepository(db),
			salesEntityClient,
			membershipIngestSvc,
			repository.NewOnboardingStepRepository(db),
		))
	}

	// onboarding_step has no ServiceNow equivalent; Postgres-only, like
	// scheduled_task_run above.
	var onboardingStepHandler *handler.OnboardingStepHandler
	if db != nil {
		onboardingStepHandler = handler.NewOnboardingStepHandler(service.NewOnboardingStepService(repository.NewOnboardingStepRepository(db), accessSvc))
	}

	// The attachment files (work item, comment-image and deployment attachments)
	// are held by the portal backends in Azure Blob Storage; this service only
	// records them and checks access. Needs a pool, because the metadata and the
	// access rules (row-level security) live in Postgres: without one the routes
	// are not registered and 404.
	var storedAttachmentHandler *handler.StoredAttachmentHandler
	var storedAttachmentSvc service.StoredAttachmentService
	var inlineImageLinker service.InlineImageLinker
	if db != nil {
		storedAttachmentRepo := repository.NewStoredAttachmentRepository(repository.NewScoped(db))
		storedAttachmentSvc = service.NewStoredAttachmentService(
			storedAttachmentRepo,
			service.StoredAttachmentLimits{
				MaxBytes:            cfg.AttachmentMaxBytes,
				InlineTotalMaxBytes: cfg.InlineImagesTotalMaxBytes,
			},
		)
		// A portal admin may delete an attachment they did not upload, asked
		// for by the CSM portal backend alone.
		storedAttachmentSvc = service.WithStoredAttachmentAdminDelete(storedAttachmentSvc, cfg.CSMPortalBackendClientID)
		// Comments created or edited from here on attach the images they show.
		inlineImageLinker, _ = storedAttachmentSvc.(service.InlineImageLinker)
		storedAttachmentHandler = handler.NewStoredAttachmentHandler(storedAttachmentSvc).
			WithUploadCleanup(service.NewAttachmentUploadCleanupService(storedAttachmentRepo, accessSvc))
	}

	// The portal-driven membership writes. Gated on a pool AND
	// cfg.HasPortalMembershipWrites() -- the flag, a Postgres-authoritative data source
	// and a complete sales-entity-service connection -- because every one of
	// these writes is half a Postgres transaction and half a Salesforce
	// call. Off by default: nil handler means the routes below are
	// never registered, so a portal built against them fails loudly with a
	// 404 rather than writing one system and not the other.
	var projectMembershipHandler *handler.ProjectMembershipHandler
	// The deferred Salesforce write ledger (migration 0249). Written by the
	// membership writes below, read by the contact lists further down for
	// the "syncing to Salesforce" status; nil without a database.
	var salesforceWriteRequestRepo repository.SalesforceWriteRequestRepository
	if db != nil {
		salesforceWriteRequestRepo = repository.NewSalesforceWriteRequestRepository(db)
	}
	// salesforceWritePublisher and stopSalesforceWriteConsumers belong to the
	// deferred Salesforce write (service.DeferredSalesforceWriteCompleter):
	// the command publisher towards sales-entity-service and the consumers
	// of its results. Both nil unless cfg.HasSalesforceDeferredWrites().
	// Released by closePublishers.
	var salesforceWritePublisher service.EventPublisherService
	var stopSalesforceWriteConsumers func()
	if db != nil && cfg.HasPortalMembershipWrites() && salesEntityClient != nil {
		writeDeps := service.MembershipWriteDeps{
			Memberships: repository.NewProjectMembershipRepository(repository.NewScoped(db)),
			Steps:       repository.NewOnboardingStepRepository(db),
			SalesEntity: salesEntityClient,
			Publisher:   projectEventPublisher,
			Failures:    eventPublishFailureSvc,
			Access:      accessSvc,
			Invitations: service.NewInvitationValidator(salesEntityClient, repository.NewAccountPartnerRepository(db)),
			Admins:      repository.NewAccountAdminRepository(db),
			UserCache:   userCacheInvalidator,
			Partners:    repository.NewAccountPartnerRepository(db),
		}
		switch {
		case cfg.HasSalesforceDeferredWrites():
			// Its own producer on its own topic: the command is consumed by
			// sales-entity-service and must not share a stream with the
			// notifications (see Config.SalesforceWriteEventHubTopic).
			salesforceWritePublisher = service.NewEventPublisherService(
				eventbus.NewProducer(eventbus.Config{
					Broker:           cfg.EventHubBroker,
					ConnectionString: cfg.EventHubConnectionString,
					Topic:            cfg.SalesforceWriteEventHubTopic,
				}),
				eventPublishFailureSvc,
			)
			writeDeps.WriteRequests = salesforceWriteRequestRepo
			writeDeps.SalesforceWritePublisher = salesforceWritePublisher
		case cfg.SalesforceDeferredWritesEnabled:
			log.Printf("SALESFORCE_DEFERRED_WRITES_ENABLED is set but Event Hub publishing is not configured and enabled; deferred Salesforce writes stay off")
		}
		membershipWriteSvc := service.NewProjectMembershipWriteService(writeDeps)
		projectMembershipHandler = handler.NewProjectMembershipHandler(membershipWriteSvc)
		if salesforceWritePublisher != nil {
			completer, ok := membershipWriteSvc.(service.DeferredSalesforceWriteCompleter)
			if !ok {
				panic("salesforce: membership write service does not implement DeferredSalesforceWriteCompleter")
			}
			stopSalesforceWriteConsumers = startSalesforceWriteResultConsumers(cfg, completer)
		}
	}

	// Allocation-app events into customer engagements; off by default (route not registered).
	var customerEngagementAllocationHandler *handler.CustomerEngagementAllocationHandler
	if db != nil && cfg.HasCustomerEngagementIngest() {
		customerEngagementAllocationHandler = handler.NewCustomerEngagementAllocationHandler(
			service.NewCustomerEngagementAllocationService(
				repository.NewCustomerEngagementAllocationRepository(repository.NewScoped(db)),
				cfg.CustomerEngagementFirefightingTypeID),
			cfg.M2MClientIDs)
	}

	// Under dual-write, a new SR raised from a GitHub issue is created in
	// ServiceNow first, through the integration service's /github-cases, and
	// takes ServiceNow's CS number and WSO2 Case ID, as a portal-created one does.
	if githubSync != nil && serviceNowIntegrationServiceClient != nil {
		if cfg.GithubServiceNowFirst() {
			service.WithServiceNowGithubCases(githubSync, service.NewSNGithubCases(serviceNowIntegrationServiceClient))
			slog.Info("github: service requests from issues are created in ServiceNow first (dual-write)")
		} else if cfg.DataSource == config.DataSourcePostgresServiceNowDualWrite {
			slog.Info("github: service requests from issues are written to Postgres only and numbered natively, SR-GH-<n> only when the repository has no project (GITHUB_SR_SERVICENOW_FIRST is off)")
		}
	}

	var snAccountHandler *handler.SNAccountHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		snAccountHandler = handler.NewSNAccountHandler(service.NewServiceNowAccountService(serviceNowIntegrationServiceClient))
	}

	accountContactRepo := repository.NewAccountContactRepository(db)
	var activeAccountContactSvc service.AccountContactService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeAccountContactSvc = service.NewServiceNowAccountContactService(serviceNowIntegrationServiceClient)
	} else {
		activeAccountContactSvc = service.NewAccountContactService(accountContactRepo, accessSvc)
	}
	accountContactHandler := handler.NewAccountContactHandler(activeAccountContactSvc)

	// Postgres modes read the Salesforce-ingested sf_* tables in the same shapes.
	var opportunityHandler *handler.OpportunityHandler
	var invoiceHandler *handler.InvoiceHandler
	var projectOpportunityLinkHandler *handler.ProjectOpportunityLinkHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		opportunityHandler = handler.NewOpportunityHandler(service.NewServiceNowOpportunityService(serviceNowIntegrationServiceClient))
		invoiceHandler = handler.NewInvoiceHandler(service.NewServiceNowInvoiceService(serviceNowIntegrationServiceClient))
		projectOpportunityLinkHandler = handler.NewProjectOpportunityLinkHandler(service.NewServiceNowProjectOpportunityLinkService(serviceNowIntegrationServiceClient))
	} else {
		sfReadRepo := repository.NewSalesforceReadRepository(db)
		opportunityHandler = handler.NewOpportunityHandler(service.NewOpportunityService(sfReadRepo, accessSvc))
		invoiceHandler = handler.NewInvoiceHandler(service.NewInvoiceService(sfReadRepo, accessSvc))
		projectOpportunityLinkHandler = handler.NewProjectOpportunityLinkHandler(service.NewProjectOpportunityLinkService(sfReadRepo, accessSvc))
	}

	projectRepo := repository.NewProjectRepository(repository.NewScoped(db))
	pgProjectSvc := service.NewProjectService(projectRepo, accessSvc)
	var activeProjectSvc service.ProjectService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeProjectSvc = service.NewServiceNowProjectService(serviceNowIntegrationServiceClient, pgProjectSvc)
	} else {
		activeProjectSvc = pgProjectSvc
	}
	projectHandler := handler.NewProjectHandler(activeProjectSvc)
	projectConsumptionHandler := handler.NewProjectConsumptionHandler(activeProjectSvc)

	projectContactRepo := repository.NewProjectContactRepository(db)
	var activeProjectContactSvc service.ProjectContactService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeProjectContactSvc = service.NewServiceNowProjectContactService(serviceNowIntegrationServiceClient)
	} else {
		activeProjectContactSvc = service.WithProjectContactSalesforceSync(
			service.NewProjectContactService(projectContactRepo, accessSvc), salesforceWriteRequestRepo)
	}
	projectContactHandler := handler.NewProjectContactHandler(activeProjectContactSvc)

	// activeProjectUpdateSvc backs PATCH /projects/{id} on every data source
	// -- see pgProjectUpdateService's own doc comment for exactly which
	// fields the Postgres data sources accept (a subset of the ServiceNow
	// contract, now including VerificationEnabled; unsupported fields are
	// rejected with a ValidationError, not silently dropped).
	// DATA_SOURCE=postgres-servicenow-dual-write also mirrors a successful
	// write to ServiceNow, asynchronously, via snWritebackDispatcher --
	// plain DATA_SOURCE=postgres never touches ServiceNow at all
	// (snWritebackDispatcher is nil in that mode, so the nil-check inside
	// NewProjectUpdateServiceWithSNWriteback's caller here never fires for
	// it). projectRepo/pgProjectSvc were already constructed above for
	// GetProject/SearchProjects.
	var activeProjectUpdateSvc service.ProjectUpdateService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeProjectUpdateSvc = service.NewServiceNowProjectUpdateService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		snProjectMirrorSvc := service.NewServiceNowProjectUpdateService(serviceNowIntegrationServiceClient)
		activeProjectUpdateSvc = service.NewProjectUpdateServiceWithSNWriteback(projectRepo, userRepo, accessSvc, snWritebackDispatcher, snProjectMirrorSvc)
	default:
		activeProjectUpdateSvc = service.NewProjectUpdateService(projectRepo, userRepo, accessSvc)
	}
	projectUpdateHandler := handler.NewProjectUpdateHandler(activeProjectUpdateSvc)

	// referenceDataRepo backs GET /projects/{id}/metadata and GET /metadata's
	// Postgres-mode choice lists (project_type rows, enum labels) -- see
	// ReferenceDataRepository's own doc comment.
	referenceDataRepo := repository.NewReferenceDataRepository(db)

	// sla-duration-policy computes its response live from the real
	// sla_policy table (see SLADurationPolicyService's own doc comment) --
	// gated on db != nil like slaStatusHandler above, since there's nothing
	// to read on a deployment with no Postgres pool at all. A fresh
	// SLAEngineRepository is constructed here rather than reusing
	// slaEngineSvc's own below: that one is nil whenever
	// cfg.CSMSLAEngineEnabled is off, but this endpoint's own read has
	// nothing to do with that toggle (a stateless wrapper over the pool
	// costs nothing extra to construct again).
	var slaDurationPolicyHandler *handler.SLADurationPolicyHandler
	if db != nil {
		slaDurationPolicyHandler = handler.NewSLADurationPolicyHandler(
			service.NewSLADurationPolicyService(repository.NewSLAEngineRepository(repository.NewScoped(db), cfg.CSEngineerRole), accessSvc))
	}

	// Every project-stats route is available on both data sources. In
	// ServiceNow mode one client-backed value satisfies all three interfaces
	// structurally, so it is built once and shared; in Postgres mode the
	// narrower metadata and case-stats services are built first and composed
	// into the full ProjectStatsService, which delegates those two methods to
	// them rather than reimplementing either.
	//
	// ProjectMetadataService and ProjectCaseStatsService remain separate
	// interfaces, and keep their own handlers, because each was portable to
	// Postgres before the rest of the bundle was.
	var (
		projectMetadataSvc  service.ProjectMetadataService
		projectCaseStatsSvc service.ProjectCaseStatsService
		projectStatsSvc     service.ProjectStatsService
	)
	if cfg.DataSource == config.DataSourceServiceNow {
		snProjectStatsSvc := service.NewServiceNowProjectStatsService(serviceNowIntegrationServiceClient)
		projectMetadataSvc, projectCaseStatsSvc, projectStatsSvc = snProjectStatsSvc, snProjectStatsSvc, snProjectStatsSvc
	} else {
		projectMetadataSvc = service.NewProjectMetadataService(referenceDataRepo)
		// accessSvc is passed in so a by-id stats read is scoped to what the
		// caller may see. Unlike the scoped list endpoints, which fold the
		// scope into their WHERE clause, the project id here comes from the
		// path and needs an explicit check.
		// SLA_DATA_SOURCE=servicenow: averageResponseTime alone is read from
		// the integration service (the local SLA table may be unsynced);
		// every other figure stays on Postgres.
		var caseStatsOpts []service.ProjectCaseStatsOption
		if cfg.SLADataSource == config.SLADataSourceServiceNow {
			caseStatsOpts = append(caseStatsOpts,
				service.WithAverageResponseSource(service.NewServiceNowAverageResponseSource(serviceNowIntegrationServiceClient)))
		}
		projectCaseStatsSvc = service.NewProjectCaseStatsService(
			repository.NewProjectCaseStatsRepository(repository.NewScoped(db)), referenceDataRepo, accessSvc, caseStatsOpts...)
		projectStatsSvc = service.NewProjectStatsService(
			repository.NewProjectStatsRepository(repository.NewScoped(db), crVisibility), referenceDataRepo, accessSvc,
			projectMetadataSvc, projectCaseStatsSvc)
	}
	projectMetadataHandler := handler.NewProjectMetadataHandler(projectMetadataSvc)
	projectCaseStatsHandler := handler.NewProjectCaseStatsHandler(projectCaseStatsSvc)
	projectStatsHandler := handler.NewProjectStatsHandler(projectStatsSvc)

	productRepo := repository.NewProductRepository(db)
	productSvc := service.NewProductService(productRepo)
	productHandler := handler.NewProductHandler(productSvc)

	var snProductHandler *handler.SNProductHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		snProductHandler = handler.NewSNProductHandler(service.NewServiceNowProductService(serviceNowIntegrationServiceClient))
	}

	var productVersionHandler *handler.ProductVersionHandler
	var snProductVersionHandler *handler.SNProductVersionHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		snProductVersionHandler = handler.NewSNProductVersionHandler(service.NewServiceNowProductVersionService(serviceNowIntegrationServiceClient))
	} else {
		productVersionRepo := repository.NewProductVersionRepository(db)
		productVersionSvc := service.NewProductVersionService(productVersionRepo)
		productVersionHandler = handler.NewProductVersionHandler(productVersionSvc)
	}

	deploymentRepo := repository.NewDeploymentRepository(repository.NewScoped(db))
	var activeDeploymentSvc service.DeploymentService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeDeploymentSvc = service.NewServiceNowDeploymentService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		// CreateDeployment is ServiceNow-first and synchronous; UpdateDeployment
		// is Postgres-first with an asynchronous ServiceNow mirror -- see
		// deploymentService.createDeploymentSNFirst/UpdateDeployment's own doc
		// comments for the full reasoning (the same CREATE-vs-UPDATE asymmetry
		// as caseService).
		snDeploymentMirrorSvc := service.NewServiceNowDeploymentService(serviceNowIntegrationServiceClient)
		activeDeploymentSvc = service.NewDeploymentServiceWithSNWriteback(deploymentRepo, snWritebackDispatcher, snDeploymentMirrorSvc)
	default:
		activeDeploymentSvc = service.NewDeploymentService(deploymentRepo)
	}
	deploymentHandler := handler.NewDeploymentHandler(activeDeploymentSvc)

	// KB features are Postgres-only, like event_publish_failures above --
	// db may be nil under DATA_SOURCE=servicenow, and a nil pool panics on
	// first query rather than at construction (CodeRabbit finding). Gate
	// the whole chain on it: nil handlers mean the KB routes below are
	// never registered when there's no database to serve them.
	var kbArticleHandler *handler.KBArticleHandler
	var kbManagerUserHandler *handler.KBManagerUserHandler
	var kbManagerGroupHandler *handler.KBManagerGroupHandler
	var knowledgeBaseHandler *handler.KnowledgeBaseHandler
	if db != nil {
		kbArticleRepo := repository.NewKBArticleRepository(db)
		kbArticleSvc := service.NewKBArticleService(kbArticleRepo, eventPublisher)
		kbArticleHandler = handler.NewKBArticleHandler(kbArticleSvc)
		kbManagerUserRepo := repository.NewKBManagerUserRepository(db)
		kbManagerUserSvc := service.NewKBManagerUserService(kbManagerUserRepo)
		kbManagerUserHandler = handler.NewKBManagerUserHandler(kbManagerUserSvc)
		kbManagerGroupRepo := repository.NewKBManagerGroupRepository(db)
		kbManagerGroupSvc := service.NewKBManagerGroupService(kbManagerGroupRepo)
		kbManagerGroupHandler = handler.NewKBManagerGroupHandler(kbManagerGroupSvc)

		knowledgeBaseRepo := repository.NewKnowledgeBaseRepository(db)
		knowledgeBaseSvc := service.NewKnowledgeBaseService(knowledgeBaseRepo)
		knowledgeBaseHandler = handler.NewKnowledgeBaseHandler(knowledgeBaseSvc)
	}

	deployedProductRepo := repository.NewDeployedProductRepository(repository.NewScoped(db))
	var activeDeployedProductSvc service.DeployedProductService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeDeployedProductSvc = service.NewServiceNowDeployedProductService(serviceNowIntegrationServiceClient, activeDeploymentSvc, activeProjectSvc)
	case config.DataSourcePostgresServiceNowDualWrite:
		// CreateDeployedProduct is ServiceNow-first and synchronous;
		// UpdateDeployedProduct is Postgres-first with an asynchronous
		// ServiceNow mirror -- see
		// deployedProductService.createDeployedProductSNFirst/UpdateDeployedProduct's
		// own doc comments for the full reasoning (the same CREATE-vs-UPDATE
		// asymmetry as deploymentService/caseService).
		snDeployedProductMirrorSvc := service.NewServiceNowDeployedProductService(serviceNowIntegrationServiceClient, activeDeploymentSvc, activeProjectSvc)
		activeDeployedProductSvc = service.NewDeployedProductServiceWithSNWriteback(deployedProductRepo, snWritebackDispatcher, snDeployedProductMirrorSvc)
		if cfg.UsageReadRoute() == config.UsageReadRoutePreviousPathFallback {
			activeDeployedProductSvc = service.WithLegacyUsageReads(activeDeployedProductSvc)
		}
	default:
		activeDeployedProductSvc = service.NewDeployedProductService(deployedProductRepo)
	}
	deployedProductHandler := handler.NewDeployedProductHandler(activeDeployedProductSvc)

	// Constructed here (rather than down near snUserHandler below) so
	// NewServiceNowCaseService can also take it — see that constructor's
	// own doc comment for what it uses it for (a direct, in-process role
	// lookup backing applyResponseSLAOnComment, not routed through HTTP).
	// Also constructed for DataSourcePostgresServiceNowDualWrite, for the same
	// reason serviceNowIntegrationServiceClient above is: the case pilot's
	// SN-mirror snCaseService instance below needs it too. Also constructed
	// when SLADataSource is servicenow, for the same reason: the SLA
	// search-delegate snCaseService instance (see below) is itself a
	// NewServiceNowCaseService and needs one too.
	var snUserService service.SNUserService
	if cfg.DataSource == config.DataSourceServiceNow || cfg.DataSource == config.DataSourcePostgresServiceNowDualWrite || cfg.SLADataSource == config.SLADataSourceServiceNow {
		snUserService = service.NewServiceNowUserService(serviceNowIntegrationServiceClient)
	}

	// snSLASearchDelegate, when non-nil, is passed to WithSLASearchDelegate
	// below for whichever DataSource branch builds a Postgres-backed
	// activeCaseSvc (default and DataSourcePostgresServiceNowDualWrite) --
	// not DataSourceServiceNow, where the whole case service is already
	// ServiceNow and there is nothing to delegate SLA-filtered searches to.
	// Built once, shared by both branches, the same nil-publisher/
	// nil-pgFallback/nil-slaEngine shape already used for snCaseMirrorSvc
	// below: a read-only search delegate needs none of those.
	var snSLASearchDelegate service.CaseService
	if cfg.SLADataSource == config.SLADataSourceServiceNow {
		snSLASearchDelegate = service.NewServiceNowCaseService(serviceNowIntegrationServiceClient, nil, nil, snUserService, cfg.CustomerRoles, cfg.CSEngineerRole, nil)
	}

	// This service's own in-process SLA engine (internal/service/sla_engine_service.go)
	// writes source='CSM' rows into the "sla" table (migration 0134's own
	// original enum intent -- see repository.SLAEngineRepository's own doc
	// comment for why this engine's clocks must never carry the
	// 'SERVICENOW' tag, which belongs to a real, independent external sync
	// job), resolving durations AND applicability from the real, decoded
	// sla_policy conditions (migrations 0250-0258). Gated on db (same reason slaStatusHandler
	// above is -- nowhere to store a clock at all with no database
	// configured) AND on cfg.CSMSLAEngineEnabled -- an explicit, named
	// toggle (default true) replacing what used to be an implicit "runs
	// wherever a database happens to be configured" posture. Every caller of
	// slaEngineSvc below (NewServiceNowCaseService, NewCaseServiceWithSNWriteback,
	// and the plain NewCaseService via WithSLAEngine) already tolerates a nil
	// SLAEngineService, so turning this off is as simple as never
	// constructing one -- no other code path needs to know why.
	var slaEngineSvc service.SLAEngineService
	if db != nil && cfg.CSMSLAEngineEnabled {
		slaEngineSvc = service.NewSLAEngineService(repository.NewSLAEngineRepository(repository.NewScoped(db), cfg.CSEngineerRole))
	}

	// Admin-only (see CaseSLARecalcService's own doc comment); nil the same
	// way slaEngineSvc itself is when the engine is off, so the route below
	// is simply never registered rather than registered against a nil
	// engine.
	var caseSLARecalcHandler *handler.CaseSLARecalcHandler
	if slaEngineSvc != nil {
		caseSLARecalcHandler = handler.NewCaseSLARecalcHandler(service.NewCaseSLARecalcService(slaEngineSvc, accessSvc, cfg.CSMPortalBackendClientID))
	}

	caseRepo := repository.NewCaseRepository(repository.NewScoped(db), crVisibility)
	var activeCaseSvc service.CaseService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		pgCaseFallbackSvc := service.NewCaseService(caseRepo, userRepo, eventPublisher, accessSvc, projectContactRepo)
		pgCaseFallbackSvc = service.WithDeletedAttachmentsForCSMPortal(pgCaseFallbackSvc, cfg.CSMPortalBackendClientID)
		pgCaseFallbackSvc = service.WithInlineImageLinker(pgCaseFallbackSvc, inlineImageLinker)
		activeCaseSvc = service.NewServiceNowCaseService(serviceNowIntegrationServiceClient, pgCaseFallbackSvc, eventPublisher, snUserService, cfg.CustomerRoles, cfg.CSEngineerRole, slaEngineSvc)
	case config.DataSourcePostgresServiceNowDualWrite:
		// Pilot: case CREATE, and UPDATE's WorkState field only.
		//
		// CREATE is ServiceNow-first and synchronous — see
		// caseService.createCaseSNFirst's own doc comment for the full
		// reasoning (a Postgres-first async create could leave a permanent
		// orphan: a Postgres row with no ServiceNow counterpart). This is
		// also what finally makes case creation work on Postgres in this
		// mode at all: CaseRepository.CreateCase's own doc comment explains
		// why Postgres can't generate work_item.number/wso2_id itself (no
		// sequence was ever added); CreateCaseFromServiceNow sidesteps that
		// by using the identity ServiceNow already generated, rather than
		// answering the still-unresolved question of what a Postgres-native
		// case number would even look like. The plain (non-fallback)
		// CreateCase path above (DataSourceServiceNow's pgCaseFallbackSvc,
		// and DataSourcePostgres/default below) is UNCHANGED and still
		// deliberately non-functional — this only unblocks the fallback
		// mode's own path.
		//
		// UPDATE mirrors State/Severity/WorkState, asynchronously, after
		// Postgres — see caseService.UpdateCase's own doc comment for
		// exactly what this mirrors and why. State/Severity joined the
		// mirror later than WorkState did, once patchCaseFields
		// (sn_case_service.go) existed: a bare PATCH with none of
		// snCaseService.UpdateCase's own read-before-write behavior (that
		// method still does a live GetCaseByID before PATCHing State/
		// Severity, which this mode must never do — patchCaseFields is a
		// separate, additional method precisely so UpdateCase itself stays
		// unchanged for live DataSource=servicenow traffic).
		//
		// CreateCaseComment mirrors the comment's content, asynchronously,
		// after Postgres — see that method's own doc comment. It uses
		// CreateBareCaseComment (sn_case_service.go), not the full
		// CreateCaseComment, for the same reason patchCaseFields exists:
		// Postgres already decided the real outcome, so ServiceNow's own
		// state-transition/event side effects must not re-run.
		//
		// snCaseMirrorSvc is a full snCaseService, exactly as constructed
		// for DataSourceServiceNow above, but it is never made the active
		// CaseService — reads always stay on Postgres in this mode. It
		// serves three purposes: CreateCase calls its CreateCase directly and
		// synchronously; UpdateCase dispatches to its patchCaseFields (via
		// the snFieldPatcher interface) through snWritebackDispatcher, asynchronously;
		// and CreateCaseComment dispatches to its CreateBareCaseComment (via the
		// snCommentMirror interface) through snWritebackDispatcher, asynchronously.
		// snCaseMirrorSvc's own slaEngine is deliberately nil here, mirroring
		// its nil publisher just above: SLA clock registration must not run
		// as a side effect of this synchronous, SN-first CreateCase call —
		// its own Postgres work_item row doesn't exist yet at this point
		// (created in caseService.createCaseSNFirst right after this call
		// returns), and "sla".work_item_id has a hard foreign key against
		// it. caseService itself registers the clocks, via its own
		// slaEngine below, once that insert has actually succeeded — see
		// registerCaseSLAClocksEvent's own doc comment for the bug this
		// fixed (every dual-write case creation silently failed clock
		// registration with a foreign-key violation).
		snCaseMirrorSvc := service.NewServiceNowCaseService(serviceNowIntegrationServiceClient, nil, nil, snUserService, cfg.CustomerRoles, cfg.CSEngineerRole, nil)
		activeCaseSvc = service.NewCaseServiceWithSNWriteback(caseRepo, userRepo, eventPublisher, accessSvc, projectContactRepo, snWritebackDispatcher, snCaseMirrorSvc, slaEngineSvc, cfg.CSEngineerRole)
		activeCaseSvc = service.WithDeletedAttachmentsForCSMPortal(activeCaseSvc, cfg.CSMPortalBackendClientID)
		activeCaseSvc = service.WithInlineImageLinker(activeCaseSvc, inlineImageLinker)
		// CreateCase rejects a case/SR whose deployed product's category
		// doesn't satisfy its project type's own Default Case/SR Creation
		// Product Category allow-list — see
		// caseService.validateDeployedProductCategoryForType's own doc
		// comment. Wired here (and in the plain-Postgres default branch
		// below), not for DataSourceServiceNow: that mode's CreateCase never
		// reaches this service's Postgres data at all.
		activeCaseSvc = service.WithProductCategoryEnforcement(activeCaseSvc, referenceDataRepo, deployedProductRepo)
		// The severity a new service request gets when none is sent.
		activeCaseSvc = service.WithServiceRequestDefaultSeverity(activeCaseSvc, cfg.ServiceRequestDefaultSeverity)
		// POST /cases/volume-trend's per-day cache -- Redis-backed or
		// in-memory, see volumeTrendCache's own construction above.
		activeCaseSvc = service.WithCaseVolumeTrendCache(activeCaseSvc, volumeTrendCache)
		if snSLASearchDelegate != nil {
			activeCaseSvc = service.WithSLASearchDelegate(activeCaseSvc, snSLASearchDelegate)
		}
		// PATCH /cases/{id} with a "type" (the CSM portal's "Change case type"):
		// moves the case between extension tables, asking ServiceNow first from
		// inside the same Postgres transaction -- see caseService.transferCaseType.
		// Without this the request is refused ("only supported for the ServiceNow
		// data source"), which is how a type change failed for every case here.
		activeCaseSvc = service.WithCaseTypeTransfer(activeCaseSvc, caseRepo)
	default:
		activeCaseSvc = service.NewCaseService(caseRepo, userRepo, eventPublisher, accessSvc, projectContactRepo)
		activeCaseSvc = service.WithDeletedAttachmentsForCSMPortal(activeCaseSvc, cfg.CSMPortalBackendClientID)
		activeCaseSvc = service.WithInlineImageLinker(activeCaseSvc, inlineImageLinker)
		// See the matching comment in the DataSourcePostgresServiceNowDualWrite
		// case above.
		activeCaseSvc = service.WithProductCategoryEnforcement(activeCaseSvc, referenceDataRepo, deployedProductRepo)
		activeCaseSvc = service.WithServiceRequestDefaultSeverity(activeCaseSvc, cfg.ServiceRequestDefaultSeverity)
		activeCaseSvc = service.WithCaseVolumeTrendCache(activeCaseSvc, volumeTrendCache)
		if snSLASearchDelegate != nil {
			activeCaseSvc = service.WithSLASearchDelegate(activeCaseSvc, snSLASearchDelegate)
		}
		// Same transfer as in the dual-write branch above, with no ServiceNow step.
		activeCaseSvc = service.WithCaseTypeTransfer(activeCaseSvc, caseRepo)
		// Without this, isSupportEngineerAuthor always returns false on this
		// data source -- the SLA response-clock completion signal and
		// events.CommentAddedPayload.IsSupportEngineerResponse never fire for
		// a plain DATA_SOURCE=postgres deployment. NewCaseServiceWithSNWriteback
		// (above) already takes csEngineerRole as a constructor parameter;
		// NewCaseService has no such parameter, hence this separate step.
		activeCaseSvc = service.WithCSEngineerRole(activeCaseSvc, cfg.CSEngineerRole)
		// Without this, s.slaEngine is always nil on this path, so CreateCase
		// never registers SLA clocks and UpdateCase never revises them on a
		// severity change -- a plain DATA_SOURCE=postgres deployment got no
		// SLA tracking at all before this. NewCaseServiceWithSNWriteback
		// (above) already takes slaEngine as a constructor parameter;
		// NewCaseService has no such parameter, hence this separate step --
		// same shape as WithCSEngineerRole just above. slaEngineSvc is nil
		// when CSM_SLA_ENGINE_ENABLED=false or no database is configured,
		// which WithSLAEngine (and every slaEngine call site) tolerates.
		activeCaseSvc = service.WithSLAEngine(activeCaseSvc, slaEngineSvc)
	}
	// Service requests: ServiceNow's "SR New Request - Acknowledge & Chat
	// Alert" flow and the sr.* events, on the operations topic (sre-events)
	// with the change-request and outage notices. Postgres-backed case
	// services only -- WithSRNotices is a no-op on the ServiceNow one -- and
	// only with a topic to publish to: without the Chat cards the flow's
	// acknowledgement would be posted with nothing announcing the SR, which
	// ServiceNow never does. SR_ALERT_SRE_TEAM_IDS then decides which teams'
	// SRs are assigned and acknowledged.
	var srEventPublisher service.EventPublisherService
	if db != nil && cfg.SREEventHubTopic != "" && cfg.EventHubBroker != "" && cfg.EventPublishingEnabled {
		srEventPublisher = service.NewEventPublisherService(
			eventbus.NewProducer(eventbus.Config{
				Broker:           cfg.EventHubBroker,
				ConnectionString: cfg.EventHubConnectionString,
				Topic:            cfg.SREEventHubTopic,
			}),
			eventPublishFailureSvc,
		)
		srNotices := service.NewSRNoticeService(
			repository.NewSRNoticeRepository(repository.NewScoped(db)), srEventPublisher, cfg.SRAlertSRETeamIDs)
		activeCaseSvc = service.WithSRNotices(activeCaseSvc, srNotices)
		// An SR created from a GitHub issue gets the same automation and card.
		// Set in place, so the GitHub handlers built above already have it.
		if githubSync != nil {
			service.WithGithubSRNotices(githubSync, srNotices)
		}
		slog.Info("service request events enabled", "topic", cfg.SREEventHubTopic, "automatedTeams", len(cfg.SRAlertSRETeamIDs))
	}
	if githubSync != nil {
		// slaEngineSvc is nil when CSM_SLA_ENGINE_ENABLED=false or no database
		// is configured; WithGithubSLAEngine then leaves the sync without one.
		service.WithGithubSLAEngine(githubSync, slaEngineSvc)
		service.WithGithubCaseStates(githubSync, activeCaseSvc)
		service.WithGithubSeverity(githubSync, activeCaseSvc)
	}
	// A customer's completed work item attachment moves its case like a comment does.
	// Set in place, so the attachment handler built above already has it.
	if storedAttachmentSvc != nil {
		service.WithStoredAttachmentCaseStates(storedAttachmentSvc, activeCaseSvc)
	}
	caseHandler := handler.NewCaseHandler(activeCaseSvc, cfg.M2MClientIDs)
	// guardCaseID refuses (404) an id-addressed /cases/{id}/... route whose id names
	// an internal-only work item (a product discussion); see refuseInternalOnlyWorkItem.
	// It is the identity wrapper unless the git-internals feature is on: with the
	// flag off these routes behave exactly as they did before it existed.
	guardCaseID := newCaseIDGuard(cfg, db)
	if db != nil {
		announcementRequestHandler = handler.NewAnnouncementRequestHandler(
			service.NewAnnouncementRequestService(repository.NewAnnouncementRequestRepository(db), activeCaseSvc, accessSvc),
		)
		scheduleSvc := service.WithScheduleAdminRoles(service.NewScheduleService(repository.NewScheduleRepository(db), accessSvc), cfg.AuthAdminRoles)
		scheduleHandler = handler.NewScheduleHandler(scheduleSvc)
		// Keep both nil interfaces when unconfigured: a nil *Client stored in
		// the interface would make the service think it has a source.
		var holidayCalendar service.HolidayCalendar
		if cfg.HolidayCalendarConfigured() {
			holidayCalendar = holidays.NewCalendarClient(cfg.HolidayCalendarBaseURL, holidays.Credentials{
				TokenURL: cfg.HolidayCalendarTokenURL, ClientID: cfg.HolidayCalendarClientID, ClientSecret: cfg.HolidayCalendarClientSecret,
			})
		}
		var employeeLocations service.EmployeeLocations
		if cfg.HREntityConfigured() {
			employeeLocations = holidays.NewEmployeeClient(cfg.HREntityBaseURL, holidays.Credentials{
				TokenURL: cfg.HREntityTokenURL, ClientID: cfg.HREntityClientID, ClientSecret: cfg.HREntityClientSecret,
			})
		}
		publicHolidayRepo := repository.NewPublicHolidayRepository(db)
		// Working on a public holiday (CRE): every refresh places the coming
		// weeks' Public holiday tags; the leads mark who works by removing
		// them and confirm the team. Whoever may change a team's rota may
		// confirm it (the schedule service's own check).
		rotaZone, zoneErr := time.LoadLocation("Asia/Colombo")
		if zoneErr != nil {
			rotaZone = time.UTC
		}
		holidayAvailabilitySvc := service.NewHolidayAvailabilityService(
			repository.NewHolidayAvailabilityRepository(db), publicHolidayRepo, accessSvc,
			service.RotaWriterCheck(scheduleSvc), rotaZone)
		holidayAvailabilityHandler = handler.NewHolidayAvailabilityHandler(holidayAvailabilitySvc)
		publicHolidaySvc := service.WithHolidayTagPlacer(
			service.NewPublicHolidayService(publicHolidayRepo, accessSvc, holidayCalendar, employeeLocations),
			holidayAvailabilitySvc)
		publicHolidayHandler = handler.NewPublicHolidayHandler(publicHolidaySvc)
		if holidayCalendar != nil || employeeLocations != nil {
			// First run shortly after start, then daily. Stopped with the
			// other background workers by closePublishers.
			ingestRetryWG.Add(1)
			go func() {
				defer ingestRetryWG.Done()
				service.RunPublicHolidayRefresh(ingestRetryCtx, publicHolidaySvc, 2*time.Minute, 24*time.Hour)
			}()
			slog.Info("team schedule public holidays: daily refresh enabled",
				"calendar", holidayCalendar != nil, "employeeLocations", employeeLocations != nil)
		} else {
			slog.Warn("team schedule public holidays: HOLIDAY_CALENDAR_* and HR_ENTITY_* unset; no refresh runs, the roster shows only stored holidays")
		}
		engagementAllocationViewHandler = handler.NewEngagementAllocationViewHandler(
			service.NewEngagementAllocationViewService(repository.NewEngagementAllocationViewRepository(db), accessSvc),
		)
		rotaGenerateHandler = handler.NewRotaGenerateHandler(
			service.NewRotaGenerateService(repository.NewScheduleRepository(db), repository.NewRotaGenerateRepository(db), accessSvc),
		)
		// Rota access: who may change the rotas beyond the team leads -- the
		// rota admin roles and each team's rota marker. A CSM admin is a token
		// Portal admin: a token role from AUTH_ADMIN_ROLES, as in the portal.
		rotaAccessHandler = handler.NewRotaAccessHandler(
			service.NewRotaAccessService(repository.NewRotaAccessRepository(db), repository.NewScheduleRepository(db), accessSvc, cfg.AuthAdminRoles),
		)
		// The rota reminders' bookkeeping, for csm-scheduled-tasks' service
		// credential only: what a reminder last sent, and the rota admins to
		// ask when a rota is not complete.
		scheduleReminderHandler = handler.NewScheduleReminderHandler(
			service.NewScheduleReminderService(repository.NewScheduleReminderRepository(db), repository.NewRotaAccessRepository(db), accessSvc),
		)
		// The rota reminders' settings: read by csm-scheduled-tasks and the Rota
		// Access tab, changed there by a CSM admin or the family's rota admin.
		rotaReminderSettingsHandler = handler.NewRotaReminderSettingsHandler(
			service.NewRotaReminderSettingsService(repository.NewRotaReminderSettingsRepository(db), repository.NewScheduleRepository(db), accessSvc, cfg.AuthAdminRoles),
		)
		// "Send now" on the same card: asked for by a CSM admin or the family's
		// rota admin, claimed and reported by csm-scheduled-tasks.
		rotaReminderRequestHandler = handler.NewRotaReminderRequestHandler(
			service.NewRotaReminderRequestService(repository.NewRotaReminderRequestRepository(db), repository.NewScheduleRepository(db), accessSvc, cfg.AuthAdminRoles),
		)
		// Postgres-only, and internal-staff-only like every other read in this
		// module: it returns staff names, addresses and rank.
		teamMemberHandler = handler.NewTeamMemberHandler(
			service.NewTeamMemberService(repository.NewTeamMemberRepository(db), accessSvc),
		)
		// Skills exist only in Postgres. Reads are internal-staff-only; a CSM
		// admin is a token role from AUTH_ADMIN_ROLES, as for rota access.
		skillHandler = handler.NewSkillHandler(
			service.NewSkillService(repository.NewSkillRepository(db), accessSvc, cfg.AuthAdminRoles, service.SkillCapabilityRoles{
				domain.SkillCapDirectory:       cfg.AuthSkillDirectoryRoles,
				domain.SkillCapReviewRequests:  cfg.AuthSkillRequestReviewerRoles,
				domain.SkillCapManageCatalogue: cfg.AuthSkillCatalogueManagerRoles,
			}),
		)
	}
	// customer_call (migration 0073) backs call requests on the Postgres
	// data source, so these routes are registered for both data sources.
	callRequestRepo := repository.NewCallRequestRepository(repository.NewScoped(db))
	var activeCallRequestSvc service.CallRequestService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeCallRequestSvc = service.NewServiceNowCallRequestService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		// CreateCallRequest mirrors to ServiceNow, asynchronously, after
		// Postgres -- see callRequestService's own doc comment for why
		// UpdateCallRequest does not (Postgres-first CREATE means
		// customer_call.id has no ServiceNow counterpart to target).
		snCallRequestMirrorSvc := service.NewServiceNowCallRequestService(serviceNowIntegrationServiceClient)
		activeCallRequestSvc = service.NewCallRequestServiceWithSNWriteback(callRequestRepo, userRepo, snWritebackDispatcher, snCallRequestMirrorSvc)
	default:
		activeCallRequestSvc = service.NewCallRequestService(callRequestRepo, userRepo)
	}
	callRequestHandler := handler.NewCallRequestHandler(activeCallRequestSvc)

	// The native implementation when the GitHub integration is enabled,
	// otherwise the ServiceNow proxy. Both are kept: cutover is per account,
	// and an account still on ServiceNow must keep filing issues the old way.
	var caseGithubIssueHandler *handler.CaseGithubIssueHandler
	switch {
	case githubClient != nil:
		// Native: files the issue against GitHub and writes the issue number
		// onto the case, which is what opens the outbound gate for it.
		caseGithubIssueHandler = handler.NewCaseGithubIssueHandler(
			service.NewCaseGithubIssueService(githubClient, githubSyncRepo, activeCaseSvc, githubLabelSet))
	case cfg.DataSource == config.DataSourceServiceNow:
		caseGithubIssueHandler = handler.NewCaseGithubIssueHandler(service.NewServiceNowCaseGithubIssueService(serviceNowIntegrationServiceClient, activeCaseSvc))
	}

	// case_escalation/case_escalation_notification_list (migration 0054)
	// now back both SearchEscalations and CreateEscalation on Postgres for
	// real -- see EscalationRepository.CreateEscalation's own doc comment
	// for the level-transition/notification-recipient rule (a port of
	// ServiceNow's EscalationNotificationUtils). This supersedes an earlier unconditional
	// unavailableCaseEscalationService stand-in that predated the schema.
	escalationNotifyCfg := repository.EscalationNotificationConfig{
		EL1AmericasTLEmails:           cfg.EscalationEL1AmericasTLEmails,
		EL2AmericasTUEmails:           cfg.EscalationEL2AmericasTUEmails,
		EL2ProductServiceEmail:        cfg.EscalationEL2ProductServiceEmail,
		EL2ProductIdentityServerEmail: cfg.EscalationEL2ProductIdentityServerEmail,
		EL2ProductDefaultEmail:        cfg.EscalationEL2ProductDefaultEmail,
	}
	escalationRepo := repository.NewEscalationRepository(repository.NewScoped(db), escalationNotifyCfg)
	var activeEscalationSvc service.EscalationService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeEscalationSvc = service.NewServiceNowEscalationService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		// CreateEscalation mirrors to ServiceNow asynchronously, best-effort,
		// via the shared snWritebackDispatcher -- see
		// escalationService.CreateEscalation's own doc comment.
		snEscalationMirrorSvc := service.NewServiceNowEscalationService(serviceNowIntegrationServiceClient)
		activeEscalationSvc = service.NewEscalationServiceWithSNWriteback(escalationRepo, userRepo, caseRepo, accessSvc, snWritebackDispatcher, snEscalationMirrorSvc)
	default:
		activeEscalationSvc = service.NewEscalationService(escalationRepo, userRepo, caseRepo, accessSvc)
	}
	// case.escalated is what emails an escalation's notification list -- on
	// for DATA_SOURCE=postgres and dual-write alike, off with
	// CASE_ESCALATION_NOTICES_ENABLED=false. Under dual-write ServiceNow's
	// "Internal Escalation notification" flow (record create on
	// sn_customerservice_case_escalation, discovery scripts 79/80) would mail
	// the mirrored row too; it is switched off where SN delivers mail. See
	// Config.CaseEscalationNoticesOn.
	if cfg.CaseEscalationNoticesOn() {
		activeEscalationSvc = service.WithEscalationNotices(activeEscalationSvc, eventPublisher)
	}
	escalationHandler := handler.NewEscalationHandler(activeEscalationSvc)
	caseEscalationSvc := service.NewCaseEscalationService(activeEscalationSvc, activeCaseSvc)
	if db != nil {
		// The ABT team leads (who may de-escalate) live in Postgres team data
		// whatever DATA_SOURCE is.
		caseEscalationSvc = service.WithCaseTeamLeads(caseEscalationSvc, escalationRepo)
		// Besides them, the people an admin named (role case_deescalator).
		caseEscalationAccessRepo := repository.NewCaseEscalationAccessRepository(db)
		caseEscalationSvc = service.WithCaseDeescalators(caseEscalationSvc, caseEscalationAccessRepo)
		caseEscalationAccessHandler = handler.NewCaseEscalationAccessHandler(
			service.NewCaseEscalationAccessService(caseEscalationAccessRepo, accessSvc, cfg.CSMPortalBackendClientID),
		)
	}
	caseEscalationHandler := handler.NewCaseEscalationHandler(caseEscalationSvc)

	changeRequestRepo := repository.NewChangeRequestRepository(repository.NewScoped(db), crVisibility)
	var activeChangeRequestSvc service.ChangeRequestService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeChangeRequestSvc = service.NewServiceNowChangeRequestService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		// Pilot extension: change request CREATE (ServiceNow-first,
		// synchronous -- see changeRequestService.createChangeRequestSNFirst's
		// own doc comment), PatchChangeRequest's best-effort asynchronous
		// ServiceNow mirror write, and DecideChangeRequestApproval's
		// best-effort asynchronous mirror write (see those methods' own doc
		// comments). Reads (GetChangeRequest, GetChangeRequestApprovals)
		// stay on Postgres in this mode; snChangeRequestMirrorSvc's
		// CreateChangeRequest/PatchChangeRequest/DecideChangeRequestApproval
		// are the only methods of it this mode ever calls.
		snChangeRequestMirrorSvc := service.NewServiceNowChangeRequestService(serviceNowIntegrationServiceClient)
		activeChangeRequestSvc = service.NewChangeRequestServiceWithSNWriteback(changeRequestRepo, userRepo, snChangeRequestMirrorSvc, snWritebackDispatcher)
		// Create checks the assignee and requester against ServiceNow first, which
		// refuses a user it has never heard of with a bare 404.
		activeChangeRequestSvc = service.WithChangeRequestSNUserLookup(activeChangeRequestSvc, snUserService)
	default:
		activeChangeRequestSvc = service.NewChangeRequestService(changeRequestRepo, userRepo)
	}
	activeChangeRequestSvc = service.WithChangeRequestInlineImageLinker(activeChangeRequestSvc, inlineImageLinker)
	changeRequestHandler := handler.NewChangeRequestHandler(activeChangeRequestSvc)

	timeCardRepo := repository.NewTimeCardRepository(repository.NewScoped(db))
	var activeTimeCardSvc service.TimeCardService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeTimeCardSvc = service.NewServiceNowTimeCardService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		// CreateTimeCard mirrors to ServiceNow, asynchronously, after
		// Postgres -- see timeCardService's own doc comment for why
		// Update/DeleteTimeCard do not (Postgres-first CREATE means
		// time_card.id has no ServiceNow counterpart to target).
		snTimeCardMirrorSvc := service.NewServiceNowTimeCardService(serviceNowIntegrationServiceClient)
		activeTimeCardSvc = service.NewTimeCardServiceWithSNWriteback(timeCardRepo, userRepo, snWritebackDispatcher, snTimeCardMirrorSvc)
	default:
		activeTimeCardSvc = service.NewTimeCardService(timeCardRepo, userRepo)
	}
	if queryHourSvc != nil {
		activeTimeCardSvc = service.WithTimeCardProjectHours(activeTimeCardSvc, queryHourSvc)
	}
	timeCardHandler := handler.NewTimeCardHandler(activeTimeCardSvc)

	// sr_category/catalog_item/catalog_item_category/catalog_variable/
	// sr_category_routing_rule (migrations 000067-000071) back the service
	// request catalog on the Postgres data source, so these routes are
	// registered for both data sources. Under dual-write, SearchCatalogs
	// still reads from ServiceNow -- see catalogService.snMirror's own doc
	// comment for why (deployed_product/routing-rule data was never
	// backfilled from ServiceNow, same gap as deployments/deployed-products/
	// instances). GetCatalogItemVariables is the exception: catalog_variable's
	// extra fields and its catalog_variable_choice table (migration 0125) are
	// kept current by a separate sync service, so that one read goes to
	// Postgres under dual-write too -- see catalogService.GetCatalogItemVariables'
	// own doc comment.
	catalogRepo := repository.NewCatalogRepository(repository.NewScoped(db))
	var activeCatalogSvc service.CatalogService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeCatalogSvc = service.NewServiceNowCatalogService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		snCatalogMirrorSvc := service.NewServiceNowCatalogService(serviceNowIntegrationServiceClient)
		activeCatalogSvc = service.NewCatalogServiceWithSNFallback(catalogRepo, snCatalogMirrorSvc)
	default:
		activeCatalogSvc = service.NewCatalogService(catalogRepo, accessSvc)
	}
	catalogHandler := handler.NewCatalogHandler(activeCatalogSvc)
	// After the switch above: a service request raised from the catalog form
	// takes its subject and description from its answers. activeCaseSvc is the
	// same *caseService the case handler already holds, so this reaches it.
	activeCaseSvc = service.WithServiceRequestCatalog(activeCaseSvc, activeCatalogSvc)
	// A service request raised from a catalog item marked csm_only (migration
	// 0311) is refused for anyone but WSO2 staff in the CSM portal. The flag is
	// Postgres-only, so the plain servicenow data source has nothing to check.
	if cfg.DataSource != config.DataSourceServiceNow {
		activeCaseSvc = service.WithCSMOnlyCatalogItemCheck(activeCaseSvc, catalogRepo)
	}

	// Case auto-closure (reminders and automatic closure of Awaiting Info /
	// Solution Proposed tickets). Needs the Postgres case tables. It acts as the
	// system user named by AUTOCLOSURE_SYSTEM_USER_EMAIL when that is set, and as
	// the system itself ("System user", no user row) when it is not. Driven by
	// operations/csm-scheduled-tasks, which is what switches it on.
	//
	// It acts through activeCaseSvc, so its comments, state changes and the close
	// follow the deployment's data source like every other case write: Postgres
	// only on DATA_SOURCE=postgres, and Postgres first with an asynchronous,
	// best-effort ServiceNow mirror on postgres-servicenow-dual-write (a failed
	// mirror is recorded in sn_writeback_failures and never fails or repeats a
	// stage). The workflow's own position (step, clock) and audit rows are
	// Postgres-only: ServiceNow has no field that API accepts for them.
	//
	// The routes are always registered. Where the feature cannot run
	// (DATA_SOURCE=servicenow, which has no Postgres case tables to work from) they answer an explicit 503 naming the reason, so an enabled scheduler
	// fails with that sentence in its alert instead of a bare 404.
	var autoclosureSvc service.AutoclosureService
	switch {
	case db == nil || cfg.DataSource == config.DataSourceServiceNow:
		autoclosureSvc = service.NewUnavailableAutoclosureService("case auto-closure needs the Postgres case tables: DATA_SOURCE must be postgres or postgres-servicenow-dual-write")
	default:
		autoclosureSvc = service.NewAutoclosureService(
			repository.NewAutoclosureRepository(repository.NewScoped(db)),
			activeCaseSvc, accessSvc, cfg.AutoclosureSystemUserEmail)
		// A case closed for inactivity is queued for the customer's own
		// verification (the Pending Verification feature) where the project
		// has that turned on.
		service.WithPendingVerificationQueue(autoclosureSvc, repository.NewPendingVerificationRepository(repository.NewScoped(db)))
	}
	autoclosureHandler := handler.NewAutoclosureHandler(autoclosureSvc)

	// Log collection for a Component Log Request. The router has no fallback
	// token: only a token GITHUB_REPO_TOKENS lists for LOG_COLLECTION_REPO may
	// send its dispatches (Config.Validate checks there is one).
	logCollectionTokens, tokErr := github.ParseRepoTokens(cfg.GithubRepoTokens)
	if tokErr != nil {
		log.Fatalf("invalid GitHub tokens: %v", tokErr)
	}
	logCollectionHandler := handler.NewLogCollectionHandler(service.NewLogCollectionService(
		activeCaseSvc, accessSvc,
		github.NewRouter(github.Config{BaseURL: cfg.GithubBaseURL}, "", logCollectionTokens),
		cfg.LogCollectionRepo, cfg.CSMPortalBackendClientID))

	// Case feedback (CSAT submissions): the ServiceNow data source reads it
	// from the backing system; both Postgres data sources read
	// work_item_feedback (migration 0102). Dual write deliberately does NOT
	// read from the backing system -- like every other read in that mode it
	// stays on Postgres -- and the CSM side never writes feedback, so there is
	// no writeback wrapper here. Routes are registered for every data source;
	// NewUnavailableFeedbackService remains only as the documented-503
	// fallback for a source with no feedback store.
	var activeFeedbackSvc service.FeedbackService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeFeedbackSvc = service.NewServiceNowFeedbackService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgres, config.DataSourcePostgresServiceNowDualWrite:
		activeFeedbackSvc = service.NewPostgresFeedbackService(repository.NewFeedbackRepository(repository.NewScoped(db)))
	default:
		activeFeedbackSvc = service.NewUnavailableFeedbackService()
	}
	feedbackHandler := handler.NewFeedbackHandler(activeFeedbackSvc)

	// Product vulnerabilities: the service follows cfg.DataSource (selection
	// and the defensive no-database fallback live in
	// newProductVulnerabilityService). In dual-write mode reads
	// (SearchProductVulnerabilities, GetProductVulnerability,
	// GetVulnerabilityMeta) are served from Postgres, avoiding the downstream
	// ServiceNow integration dependency and user-level ACL issues on static
	// metadata; SyncProductVulnerabilities writes to Postgres too.
	// The ServiceNow client may exist for SLA/attachment reads alone, so its
	// presence says nothing about this service's data source.
	var productVulnerabilityRepo repository.ProductVulnerabilityRepository
	if db != nil {
		productVulnerabilityRepo = repository.NewProductVulnerabilityRepository(db)
	}
	var snProductVulnerabilitySvc service.ProductVulnerabilityService
	if serviceNowIntegrationServiceClient != nil {
		snProductVulnerabilitySvc = service.NewServiceNowProductVulnerabilityService(serviceNowIntegrationServiceClient)
	}
	activeProductVulnerabilitySvc := newProductVulnerabilityService(cfg.DataSource, productVulnerabilityRepo, snProductVulnerabilitySvc, productVulnerabilityOptionsCache)
	productVulnerabilityHandler := handler.NewProductVulnerabilityHandler(activeProductVulnerabilitySvc, cfg.M2MClientIDs)

	// incident/problem/incident_task/conversation (migrations 000057-000060,
	// 000066) -- see incident_repo.go/problem_repo.go's own doc comments for
	// what's implemented (reads) vs. still ServiceUnavailableError (writes
	// needing work_item.number generation or undiscoverable business rules).
	incidentRepo := repository.NewIncidentRepository(repository.NewScoped(db), cfg.IncidentExtraAssignmentGroupIDs...)
	var activeIncidentSvc service.IncidentService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeIncidentSvc = service.NewServiceNowIncidentService(serviceNowIntegrationServiceClient, incidentEventPublisher)
	case config.DataSourcePostgresServiceNowDualWrite:
		// Pilot extension: incident CREATE only, same ServiceNow-first,
		// synchronous shape as the case pilot above -- see
		// incidentService.createIncidentSNFirst's own doc comment. Reads
		// stay on Postgres in this mode; snIncidentMirrorSvc's CreateIncident
		// is the only method of it this mode ever calls.
		//
		// eventPublisher is passed through here (unlike snCaseMirrorSvc's nil
		// publisher/access args above, which are inert for case because
		// caseService's own CreateCase response building doesn't need them).
		// The mirror is built with publisher=nil deliberately (unlike a
		// plain DataSourceServiceNow instance) -- its own automatic publish
		// fires right after the ServiceNow POST returns, before the
		// Postgres insert this mode's reads depend on has even been
		// attempted, which is exactly the premature-event bug CodeRabbit
		// flagged on PR #1922. incident.created is instead published by
		// createIncidentSNFirst itself, after that Postgres insert
		// succeeds -- see NewIncidentServiceWithSNMirror's own doc comment
		// and publishIncidentCreatedEvent's.
		//
		// snWritebackDispatcher (the single shared instance constructed once
		// above) is reused as-is for incident UPDATE's async ServiceNow
		// mirror -- a *SNWritebackDispatcher is just a fixed background
		// worker pool plus one sn_writeback_failures repository, nothing
		// case-specific about it, so a second instance would only mean a
		// second, redundant worker pool.
		snIncidentMirrorSvc := service.NewServiceNowIncidentMirrorService(serviceNowIntegrationServiceClient)
		activeIncidentSvc = service.NewIncidentServiceWithSNMirror(incidentRepo, userRepo, snIncidentMirrorSvc, incidentEventPublisher, snWritebackDispatcher)
	default:
		// DATA_SOURCE=postgres: the platform creates incidents itself, so it publishes incident.created
		// (what the call-escalation ladders start from) and takes work notes, with no ServiceNow behind it.
		activeIncidentSvc = service.NewIncidentServiceWithPublisher(incidentRepo, userRepo, incidentEventPublisher)
	}
	// This engine's own in-process SLA clock registration/revision/state
	// effects, now also wired into incidents (previously case-only) -- see
	// SLAEngineService.RegisterIncidentClocks' own doc comment. Same
	// slaEngineSvc instance constructed above for cases (nil when
	// CSM_SLA_ENGINE_ENABLED=false or no database, which
	// WithIncidentSLAEngine tolerates); reaches every branch above
	// (DataSourceServiceNow's *snIncidentService, the dual-write mirror's
	// own *incidentService, and the plain-Postgres default's
	// *incidentService) through this one decorator call, mirroring
	// activeCaseSvc's identical WithSLAEngine wiring. Only one real
	// sla_policy row currently matches anything for incidents -- see that
	// doc comment for which one and why everything else is a safe no-op for
	// now.
	activeIncidentSvc = service.WithIncidentSLAEngine(activeIncidentSvc, slaEngineSvc)
	// SLA_DATA_SOURCE=servicenow: SLA-filtered incident search/aggregate is
	// answered by a read-only ServiceNow-backed incident service instead of the
	// Postgres sla_live query, the same routing the case service gets via
	// snSLASearchDelegate. Not DataSourceServiceNow, where the whole incident
	// service is already ServiceNow-backed.
	if cfg.SLADataSource == config.SLADataSourceServiceNow && cfg.DataSource != config.DataSourceServiceNow {
		activeIncidentSvc = service.WithSLASearchDelegate(activeIncidentSvc, service.NewServiceNowIncidentMirrorService(serviceNowIntegrationServiceClient))
	}
	// Which Special Ops team a handoff goes to, and which GitHub repository
	// its internal issue goes to, is configuration. A value that does not
	// parse would silently offer no handoff anywhere; refuse to start instead.
	handoffConfig, handoffErr := service.ParseSpecialistHandoffConfig(cfg.SpecialistHandoffConfig)
	if handoffErr != nil {
		log.Fatalf("invalid specialist handoff configuration: %v", handoffErr)
	}
	if db != nil {
		// A team configured without a groupId hands off to its Team Schedule
		// team's group; read those teams before the configuration is shared.
		resolveCtx, cancelResolve := context.WithTimeout(context.Background(), 15*time.Second)
		service.ResolveSpecialistHandoffTeamGroups(resolveCtx, repository.NewSpecialistHandoffGroupRepository(db), handoffConfig)
		cancelResolve()
	}
	activeIncidentSvc = service.WithSpecialistHandoffConfig(activeIncidentSvc, handoffConfig)
	// The handoff's GitHub issue links back to the incident in the CSM portal.
	activeIncidentSvc = service.WithHandoffPortalBaseURL(activeIncidentSvc, cfg.CSMPortalBaseURL)
	if db != nil {
		// Case Paging: who is on each tier of a team's paging chain, picked on
		// the Team Schedule's Case Paging tab, and whether each chain would
		// reach someone over the next days. Postgres-only, like the
		// memberships and the rota it reads. Built here, after the handoff
		// routing, because the readiness check reads which SME team each
		// handoff dialog team pages.
		pagingChainHandler = handler.NewPagingChainHandler(
			// Test calls go out on the main shared topic (eventPublisher), not
			// the incident one: a test call belongs to no incident.
			service.NewPagingChainService(repository.NewPagingChainRepository(db), repository.NewPagingContactRepository(db),
				accessSvc, handoffConfig, eventPublisher),
		)
		// Case Alerts settings: the chat rooms and ServiceNow group routes the
		// paging ladders use, changed on the Alert Settings tab instead of a
		// Choreo secret. csm-notification-service reads them only when it runs
		// with PAGING_CONFIG_SOURCE set.
		// Weekly migration case scan: the long-running migration engagements,
		// bucketed by the tags the CS team keeps on them, for the scheduled
		// task that mails the scan to the teams' mail groups.
		migrationCaseReportHandler = handler.NewMigrationCaseReportHandler(
			service.NewMigrationCaseReportService(
				repository.NewMigrationCaseReportRepository(repository.NewScoped(db)),
				service.MigrationCaseReportConfig{
					HoldTag:           cfg.MigrationCaseReportHoldTag,
					AccountsTag:       cfg.MigrationCaseReportAccountsTag,
					RecipientTeamKeys: cfg.MigrationCaseReportTeamKeys,
				}))
		// Monthly deprecated product usage report: customers running a
		// product version whose support status is Deprecated in Primary
		// Production, for the scheduled task that mails it to account
		// managers and CS leadership. It reads deployed products from
		// Postgres, so it is offered only when they are read from Postgres
		// (UsageReadRoute): in any other mode the route is absent and the
		// task fails loudly instead of mailing an incomplete report.
		if cfg.UsageReadRoute() == config.UsageReadRoutePostgres {
			deprecatedProductUsageReportHandler = handler.NewDeprecatedProductUsageReportHandler(
				service.NewDeprecatedProductUsageReportService(
					repository.NewDeprecatedProductUsageReportRepository(repository.NewScoped(db))))
		}
		// Long-open cases report: the cases still being worked on after a
		// given age, in two tables by their project's onboarding status. It
		// reads the Postgres case tables only, so it is not offered when cases
		// are served from the other data source: a database pool can exist
		// there too, and the report would be incomplete without saying so.
		if cfg.DataSource != config.DataSourceServiceNow {
			longOpenCaseReportHandler = handler.NewLongOpenCaseReportHandler(
				service.NewLongOpenCaseReportService(
					repository.NewLongOpenCaseReportRepository(repository.NewScoped(db)),
					service.LongOpenCaseReportConfig{
						ProjectTypes:                           cfg.LongOpenCasesReportProjectTypes,
						ExcludedTags:                           cfg.LongOpenCasesReportExcludedTags,
						OpenBeforeYesterdayProjectTypes:        cfg.OpenBeforeYesterdayReportProjectTypes,
						OpenBeforeYesterdayProductProjectTypes: cfg.OpenBeforeYesterdayReportProductProjectTypes,
					}))
			// MTTR report: average time from a case's creation to its last
			// entry into Solution Proposed, by severity band (S1-S4, S1-S3,
			// S1, S2, S3, S4) and trailing window (1/3/6/12 months), read
			// from the Postgres case/work_item_activity tables only -- same
			// reason as the long-open-cases report above.
			mttrReportHandler = handler.NewMTTRReportHandler(
				service.NewMTTRReportService(
					repository.NewMTTRReportRepository(repository.NewScoped(db))))
		}
		// Runbooks: the alert-name to runbook catalog, matched against every new incident's subject.
		runbookRepo = repository.NewRunbookRepository(db)
		runbookHandler = handler.NewRunbookHandler(service.NewRunbookService(runbookRepo))
		// WSO2 Cloud tab requests: internal callers only (migration 0311).
		// A customer upgrade is checked and linked in Salesforce through Sales Entity; without it only internal
		// upgrades can be raised.
		var wso2CloudSalesforce service.WSO2CloudSalesforce
		if salesEntityClient != nil {
			wso2CloudSalesforce = salesEntityClient
		}
		wso2CloudRequestHandler = handler.NewWSO2CloudRequestHandler(
			service.NewWSO2CloudRequestService(repository.NewWSO2CloudRequestRepository(db), accessSvc, wso2CloudSalesforce, cfg.CSMPortalBackendClientID))
		// WSO2 Cloud orgs' monthly active users (migration 0323): written by csm-scheduled-tasks' wso2_cloud_mau job,
		// read by the CSM portal.
		wso2CloudMAUHandler = handler.NewWSO2CloudMAUHandler(
			service.NewWSO2CloudMAUService(repository.NewWSO2CloudMAURepository(db)))
		// Standard change templates and the proposals that create, modify or
		// retire them: internal callers only.
		standardChangeRepo = repository.NewStandardChangeRepository(repository.NewScoped(db))
		standardChangeHandler = handler.NewStandardChangeHandler(service.NewStandardChangeService(standardChangeRepo, accessSvc))
		// From here on a standard change is raised from a template of this
		// catalogue (the change request service is a pointer the handler shares; a
		// ServiceNow-backed one is returned unchanged).
		service.WithStandardChangeTemplates(activeChangeRequestSvc, standardChangeRepo)
		portalBannerHandler = handler.NewPortalBannerHandler(
			service.NewPortalBannerService(repository.NewPortalBannerRepository(db), accessSvc, cfg.CSMPortalBackendClientID),
		)
		// Product catalogue routes of the products API: editable by
		// AUTH_PRODUCT_CATALOG_MANAGER_ROLES and by CSM admins. Postgres data
		// source only: in ServiceNow mode the product searches read ServiceNow.
		if cfg.DataSource != config.DataSourceServiceNow {
			productCatalogHandler = handler.NewProductCatalogHandler(
				service.NewProductCatalogService(repository.NewProductCatalogRepository(db),
					repository.NewProductRepository(db), repository.NewProductVersionRepository(db), accessSvc,
					append(append([]string{}, cfg.AuthProductCatalogManagerRoles...), cfg.AuthAdminRoles...)),
			)
		}
		// Monthly product regression reports: one business unit's regression
		// cases whose fix ETA was shared last month, for the scheduled task
		// that mails one report per unit.
		productRegressionReportHandler = handler.NewProductRegressionReportHandler(
			service.NewProductRegressionReportService(
				repository.NewProductRegressionReportRepository(repository.NewScoped(db)),
				service.ProductRegressionReportConfig{Tag: cfg.ProductRegressionReportTag}))
		// Monthly EOL product usage report: customers running a product
		// version past its EOL date in Primary Production, for the scheduled
		// task that mails it to account managers and CS leadership. Offered
		// only when deployed products are read from Postgres, for the same
		// reason as the deprecated product usage report above.
		if cfg.UsageReadRoute() == config.UsageReadRoutePostgres {
			eolProductUsageReportHandler = handler.NewEolProductUsageReportHandler(
				service.NewEolProductUsageReportService(
					repository.NewEolProductUsageReportRepository(repository.NewScoped(db))))
		}
		// Weekly SLA breach reports: the clocks that breached last week, under
		// each report's own stage and onboarding-status filters, for the
		// scheduled tasks that mail them.
		slaBreachReportHandler = handler.NewSLABreachReportHandler(
			service.NewSLABreachReportService(
				repository.NewSLABreachReportRepository(repository.NewScoped(db))))
		caseAlertSettingsHandler = handler.NewCaseAlertSettingsHandler(
			service.NewCaseAlertSettingsService(repository.NewCaseAlertSettingsRepository(db), repository.NewPagingChainRepository(db), accessSvc,
				service.CaseAlertSettingsConfig{
					AdminRoles:       cfg.AuthAdminRoles,
					SecretKey:        cfg.CaseAlertsSecretKey,
					SecretKeyID:      cfg.CaseAlertsSecretKeyID,
					RuntimeClientIDs: cfg.CaseAlertsRuntimeClientIDs,
					Environment:      cfg.CaseAlertsEnvironment,
				}),
		)
	}
	// One GitHub client per credential the products name, independent of the
	// change-request sync. A credential with no token is logged, not fatal:
	// its handoffs still go through and report that no issue was filed.
	handoffToken, tokenErr := service.ParseSpecialistHandoffGithubTokens(cfg.SpecialistHandoffGithubTokens, cfg.GithubToken)
	if tokenErr != nil {
		log.Fatalf("invalid specialist handoff GitHub tokens: %v", tokenErr)
	}
	handoffIssueClients := service.SpecialistHandoffIssueClients{}
	for _, credential := range handoffConfig.Credentials() {
		token := handoffToken(credential)
		if token == "" {
			slog.Warn("specialist handoff: no GitHub token for credential; its handoffs will file no issue", "credential", credential)
			continue
		}
		handoffIssueClients[credential] = github.NewClient(github.Config{BaseURL: cfg.GithubBaseURL, Token: token})
	}
	activeIncidentSvc = service.WithHandoffIssueCreators(activeIncidentSvc, handoffIssueClients)
	// The team an incident gets when its service has no support group
	// (resolveAssignmentGroup). Checked once in the background: a missing or
	// groupless default is logged, never fatal -- the create still works, it
	// just leaves such incidents unassigned.
	activeIncidentSvc = service.WithIncidentDefaultService(activeIncidentSvc, cfg.IncidentDefaultServiceID)
	activeIncidentSvc = service.WithIncidentExtraAssignmentGroups(activeIncidentSvc, cfg.IncidentExtraAssignmentGroupIDs)
	// The SRE alert pipeline raises incidents through this same incident service, so an alert-born incident is
	// assigned, published and given SLA clocks like one raised through POST /incidents.
	if cfg.AlertConsumerEnabled() && db != nil {
		stopAlertPipeline = startAlertPipeline(cfg, db, activeIncidentSvc)
	} else if cfg.AlertQueuesWithoutPipeline() {
		// Queues set up with the pipeline off look like a running pipeline that decides nothing, so say why at startup.
		slog.Warn("alert pipeline off: alert queues are configured but ALERTING_VERSION leaves the pipeline off, so they are not read; set ALERTING_VERSION to hybrid or v2 to run it",
			"alertingVersion", cfg.AlertingVersion)
	}
	if cfg.IncidentDefaultServiceID != "" && (db != nil || cfg.DataSource == config.DataSourceServiceNow) {
		go service.CheckIncidentDefaultService(context.Background(), activeIncidentSvc, cfg.IncidentDefaultServiceID)
	}
	incidentHandler := handler.NewIncidentHandler(activeIncidentSvc)

	problemRepo := repository.NewProblemRepository(repository.NewScoped(db))
	var activeProblemSvc service.ProblemService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeProblemSvc = service.NewServiceNowProblemService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		// Pilot extension: problem CREATE (ServiceNow-first, synchronous,
		// same shape as the case/incident/change-request pilots above -- see
		// problemService.createProblemSNFirst's own doc comment) plus problem
		// UPDATE (Postgres-first, best-effort async ServiceNow mirror -- see
		// problemService.UpdateProblem's own doc comment). Reads stay on
		// Postgres in this mode; snProblemMirrorSvc's CreateProblem/
		// UpdateProblem are the only methods of it this mode ever calls.
		//
		// snWritebackDispatcher (the single shared instance constructed once
		// above) is reused as-is for problem UPDATE's async ServiceNow
		// mirror, same as incident's own dual-write branch above.
		snProblemMirrorSvc := service.NewServiceNowProblemService(serviceNowIntegrationServiceClient)
		activeProblemSvc = service.NewProblemServiceWithSNMirror(problemRepo, snProblemMirrorSvc, snWritebackDispatcher)
		// Resolving an incident as Solved (Workaround) creates its problem in
		// both stores, in the resolve request (workaround_problem.go); the
		// background post-resolution flow skips it in this mode (main.go).
		// Set in place, so incidentHandler above already has it.
		if creator, ok := activeProblemSvc.(service.WorkaroundProblemCreator); ok {
			activeIncidentSvc = service.WithWorkaroundProblemCreator(activeIncidentSvc, creator)
		}
	default:
		activeProblemSvc = service.NewProblemService(problemRepo)
	}
	problemHandler := handler.NewProblemHandler(activeProblemSvc)

	// Incident auto-close: closes incidents left RESOLVED for 14 days
	// (POST /incidents/autoclose, driven by operations/csm-scheduled-tasks'
	// incident_autoclose task). Like case auto-closure above, it closes through
	// the deployment's incident service, as the same system user
	// (AUTOCLOSURE_SYSTEM_USER_EMAIL), so in dual-write the close is mirrored
	// to the backing data source like any other incident update. Always
	// registered; without the Postgres incident tables it answers 503 (the
	// reason is logged), like the case auto-closure routes.
	var incidentAutocloseSvc service.IncidentAutocloseService
	if db == nil || cfg.DataSource == config.DataSourceServiceNow {
		incidentAutocloseSvc = service.NewUnavailableIncidentAutocloseService("incident auto-close needs the Postgres incident tables: DATA_SOURCE must be postgres or postgres-servicenow-dual-write")
	} else {
		incidentAutocloseSvc = service.NewIncidentAutocloseService(repository.NewIncidentAutocloseRepository(repository.NewScoped(db)),
			activeIncidentSvc, accessSvc, cfg.AutoclosureSystemUserEmail)
	}
	incidentAutocloseHandler := handler.NewIncidentAutocloseHandler(incidentAutocloseSvc)

	var alertHandler *handler.AlertHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		alertHandler = handler.NewAlertHandler(service.NewServiceNowAlertService(serviceNowIntegrationServiceClient))
	}

	var smartAlertHandler *handler.SmartAlertHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		smartAlertHandler = handler.NewSmartAlertHandler(service.NewServiceNowSmartAlertService(serviceNowIntegrationServiceClient))
	}

	incidentTaskRepo := repository.NewIncidentTaskRepository(repository.NewScoped(db))
	var activeIncidentTaskSvc service.IncidentTaskService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeIncidentTaskSvc = service.NewServiceNowIncidentTaskService(serviceNowIntegrationServiceClient)
	} else {
		activeIncidentTaskSvc = service.NewIncidentTaskService(incidentTaskRepo)
	}
	incidentTaskHandler := handler.NewIncidentTaskHandler(activeIncidentTaskSvc)

	conversationRepo := repository.NewConversationRepository(repository.NewScoped(db))
	var activeConversationSvc service.ConversationService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		activeConversationSvc = service.NewServiceNowConversationService(serviceNowIntegrationServiceClient)
	case config.DataSourcePostgresServiceNowDualWrite:
		// CreateConversation is ServiceNow-first and synchronous;
		// UpdateConversation mirrors to ServiceNow asynchronously,
		// best-effort, via the shared snWritebackDispatcher -- see
		// conversationService's snMirror doc comment.
		snConversationMirrorSvc := service.NewServiceNowConversationService(serviceNowIntegrationServiceClient)
		activeConversationSvc = service.NewConversationServiceWithSNWriteback(conversationRepo, snWritebackDispatcher, snConversationMirrorSvc)
	default:
		activeConversationSvc = service.NewConversationService(conversationRepo)
	}
	conversationHandler := handler.NewConversationHandler(activeConversationSvc)

	var outageNotificationHandler *handler.OutageNotificationHandler
	var outageCommunicationHandler *handler.OutageCommunicationHandler
	if cfg.HasDatabase() {
		outageNotificationHandler = handler.NewOutageNotificationHandler(
			service.NewOutageNotificationService(
				repository.NewOutageNotificationRepository(db), accessSvc))
		outageCommunicationHandler = handler.NewOutageCommunicationHandler(
			service.NewOutageCommunicationService(
				repository.NewOutageCommunicationRepository(db), accessSvc))
	}

	// *** THE else BRANCH IS THE WHOLE FIX. *** Before it, these endpoints
	// existed ONLY under DataSourceServiceNow, so a deployment running
	// postgres or postgres-servicenow-dual-write registered no outage routes
	// at all and the portal's Outages page got 404 page not found from the
	// mux -- which is exactly what staging was serving.
	//
	// It also matters for the cloud status port: its sweep reads the Postgres
	// outage table, so a portal-created outage has to land there to be seen.
	// Creating it in ServiceNow instead leaves the sweep reading nothing and
	// looks like a defect in the webhook port rather than a routing choice.
	var outageHandler *handler.OutageHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		outageHandler = handler.NewOutageHandler(service.NewServiceNowOutageService(serviceNowIntegrationServiceClient))
	} else if cfg.HasDatabase() {
		outageSvc := service.NewOutageService(repository.NewOutageRepository(repository.NewScoped(db)))
		// The status page hears about a declared or ended outage from the
		// write itself: outage.status_page_due on sre-events, posted by
		// csm-notification-service. Needs the operations topic and the
		// status-page scope; without either, csm-scheduled-tasks posts on
		// its tick as before.
		if srEventPublisher != nil && len(cfg.CloudStatusServiceIDs) > 0 {
			outageSvc = service.WithOutageCloudStatus(outageSvc, service.WithCloudStatusPublisher(
				service.NewCloudStatusService(repository.NewCloudStatusRepository(db), cfg.CloudStatusServiceIDs),
				srEventPublisher))
			slog.Info("cloud status: outage writes publish outage.status_page_due", "topic", cfg.SREEventHubTopic)
		}
		outageHandler = handler.NewOutageHandler(outageSvc)
	}

	// cloudStatusHandler is Postgres-only, and unconditionally so even though
	// the outage endpoints above are ServiceNow-only. It reads the mirrored
	// `outage` table directly rather than through the integration service:
	// the sweep is a background decision over every in-scope outage, not a
	// user-facing read, and routing it through ServiceNow would both reproduce
	// the flow it is replacing and make the port depend on the system being
	// decommissioned.
	// The public status dashboard's reads, consumed by
	// wso2-enterprise/uptime-dashboard via csm-integration-service. They
	// replace five ServiceNow Scripted REST APIs and have no
	// ServiceNow-backed counterpart here.
	//
	// *** GATED ON db != nil LIKE EVERY OTHER POSTGRES-ONLY HANDLER. *** An
	// earlier version built these unconditionally. With
	// DATA_SOURCE=servicenow the pool is nil, so the first request to any
	// /cloud-status or /internal/cloud-status route dereferenced nil --
	// Recovery caught the panic and returned a 500, which is a confusing
	// answer to a route that simply is not available in that mode. Leaving
	// them unregistered gives an honest 404 instead.
	var cloudStatusDashboardHandler *handler.CloudStatusDashboardHandler
	var cloudStatusHandler *handler.CloudStatusHandler
	// availabilityHandler is the PRODUCER for the three dashboard endpoints
	// above. They read service_availability; until now nothing in Postgres
	// wrote it -- csm-sync-service mirrors ServiceNow's output, so at cutover
	// the uptime figures would stop advancing with no error anywhere.
	var availabilityHandler *handler.AvailabilityHandler
	if db != nil {
		cloudStatusDashboardHandler = handler.NewCloudStatusDashboardHandler(
			service.NewCloudStatusDashboardService(repository.NewCloudStatusDashboardRepository(db)),
		)
		cloudStatusHandler = handler.NewCloudStatusHandler(
			service.NewCloudStatusService(repository.NewCloudStatusRepository(db), cfg.CloudStatusServiceIDs),
		)
		availabilitySvc, err := service.NewAvailabilityService(
			repository.NewAvailabilityRepository(db), cfg.AvailabilityTimezone)
		if err != nil {
			// A bad zone mis-dates every row the sweep writes, so this is a
			// startup error rather than a fallback.
			log.Fatalf("availability service: %v", err)
		}
		availabilityHandler = handler.NewAvailabilityHandler(availabilitySvc)
	}
	// globalHandler is wired for both data sources now: GetSystemMetadata has
	// a Postgres-backed implementation (globalService, reusing
	// referenceDataRepo above); GlobalSearch does not yet, and returns a
	// clear error in Postgres mode rather than 404 -- see globalService's own
	// doc comment.
	var globalHandler *handler.GlobalHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		globalHandler = handler.NewGlobalHandler(service.NewServiceNowGlobalService(serviceNowIntegrationServiceClient))
	} else {
		globalHandler = handler.NewGlobalHandler(service.NewGlobalService(
			referenceDataRepo,
			repository.NewGlobalSearchRepository(repository.NewScoped(db), crVisibility),
			accessSvc,
		))
	}

	// instance/usage tracking tables (migration 0054) -- see
	// instance_repo.go's own doc comment for the caveats around resolving an
	// instance's project/deployment/deployed-product references on this data
	// source.
	instanceRepo := repository.NewInstanceRepository(repository.NewScoped(db))
	var activeInstanceSvc service.InstanceService
	// Read source comes from cfg.UsageReadRoute (DATA_SOURCE x
	// PRODUCT_CONSUMPTION_DATA_READ_MODE); see config.UsageReadMode.
	switch cfg.UsageReadRoute() {
	case config.UsageReadRouteServiceNowOnly:
		activeInstanceSvc = service.NewServiceNowInstanceService(serviceNowIntegrationServiceClient)
	case config.UsageReadRoutePreviousPathFallback:
		// PRODUCT_CONSUMPTION_DATA_READ_MODE=legacy under dual-write: the previous read path
		// (see service.NewInstanceServiceWithSNFallback's own doc comment
		// for the backfill gap it existed to paper over).
		snInstanceMirrorSvc := service.NewServiceNowInstanceService(serviceNowIntegrationServiceClient)
		activeInstanceSvc = service.NewInstanceServiceWithSNFallback(instanceRepo, snInstanceMirrorSvc)
	default:
		// Postgres directly, by explicit product decision (PRODUCT_CONSUMPTION_DATA_READ_MODE
		// default). No fallback is wired up here.
		activeInstanceSvc = service.NewInstanceService(instanceRepo)
	}
	instanceHandler := handler.NewInstanceHandler(activeInstanceSvc)

	// Postgres-only: ServiceNow has no air-gapped field to read or mirror.
	var deploymentAirGapHandler *handler.DeploymentAirGapHandler
	if db != nil {
		deploymentAirGapHandler = handler.NewDeploymentAirGapHandler(
			service.NewDeploymentAirGapService(repository.NewDeploymentAirGapRepository(repository.NewScoped(db))))
	}

	var instanceIngestionHandler *handler.InstanceIngestionHandler
	if db != nil {
		instanceIngestionRepo := repository.NewInstanceIngestionRepository(repository.NewScoped(db),
			repository.WithMonthlyRollupOnImport(cfg.UsageRollupEnabled))
		instanceIngestionSvc := service.NewInstanceIngestionService(instanceIngestionRepo)
		instanceIngestionHandler = handler.NewInstanceIngestionHandler(instanceIngestionSvc)
	}

	itServiceRepo := repository.NewITServiceRepository(db)
	var activeITServiceSvc service.ITServiceService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeITServiceSvc = service.NewServiceNowITServiceService(serviceNowIntegrationServiceClient)
	} else {
		activeITServiceSvc = service.NewITServiceService(itServiceRepo)
	}
	itServiceHandler := handler.NewITServiceHandler(activeITServiceSvc)

	serviceOfferingRepo := repository.NewServiceOfferingRepository(db)
	var activeServiceOfferingSvc service.ServiceOfferingService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeServiceOfferingSvc = service.NewServiceNowServiceOfferingService(serviceNowIntegrationServiceClient)
	} else {
		activeServiceOfferingSvc = service.NewServiceOfferingService(serviceOfferingRepo)
	}
	serviceOfferingHandler := handler.NewServiceOfferingHandler(activeServiceOfferingSvc)

	groupRepo := repository.NewGroupRepository(db, cfg.IncidentExtraAssignmentGroupIDs...)
	var activeGroupSvc service.GroupService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeGroupSvc = service.NewServiceNowGroupService(serviceNowIntegrationServiceClient)
	} else {
		activeGroupSvc = service.NewGroupService(groupRepo)
	}
	groupHandler := handler.NewGroupHandler(activeGroupSvc)

	// Same gap as the outage handler above, and the outage form depends on
	// it: its configuration-item picker is this search, so a nil handler here
	// makes the create page unusable even once the outage routes exist.
	var configurationItemHandler *handler.ConfigurationItemHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		configurationItemHandler = handler.NewConfigurationItemHandler(service.NewServiceNowConfigurationItemService(serviceNowIntegrationServiceClient))
	} else if cfg.HasDatabase() {
		configurationItemHandler = handler.NewConfigurationItemHandler(service.NewConfigurationItemService(db))
	}

	commentRepo := repository.NewCommentRepository(repository.NewScoped(db), crVisibility)
	var activeCommentSvc service.CommentService
	switch cfg.DataSource {
	case config.DataSourceServiceNow:
		// Its only event is incident.comment_added, so it takes the incident
		// publisher.
		activeCommentSvc = service.NewServiceNowCommentService(serviceNowIntegrationServiceClient, incidentEventPublisher)
	case config.DataSourcePostgresServiceNowDualWrite:
		// CreateComment mirrors to ServiceNow, asynchronously, after
		// Postgres -- see commentService's own doc comment. This is separate
		// from case's own comment mirror (CreateCaseComment/CreateBareCaseComment),
		// which backs the case-scoped comment routes, not these generic ones.
		//
		// The mirror carries eventPublisher rather than nil: it is the only
		// thing on this path that publishes at all (the Postgres comment
		// service publishes nothing), so without it an incident comment in
		// dual-write mode would emit no incident.comment_added, and an
		// elevation-triggered escalation ladder would lose its only stop
		// signal. There is no double-publish risk for the same reason.
		snCommentMirrorSvc := service.NewServiceNowCommentService(serviceNowIntegrationServiceClient, incidentEventPublisher)
		activeCommentSvc = service.NewCommentServiceWithSNWriteback(commentRepo, userRepo, snWritebackDispatcher, snCommentMirrorSvc)
	default:
		activeCommentSvc = service.NewCommentService(commentRepo, userRepo)
	}
	activeCommentSvc = service.WithCommentInlineImageLinker(activeCommentSvc, inlineImageLinker)
	commentHandler := handler.NewCommentHandler(activeCommentSvc)

	taskSlaRepo := repository.NewTaskSlaRepository(repository.NewScoped(db))
	var activeTaskSlaSvc service.TaskSlaService
	// Selected by SLADataSource, not DataSource -- this is what backs a
	// case's SLA display (GET /slas/{id}, POST /slas/search), and can be
	// switched to ServiceNow independent of which data source every other
	// entity reads from. See config.SLADataSource's own doc comment.
	if cfg.SLADataSource == config.SLADataSourceServiceNow {
		activeTaskSlaSvc = service.NewServiceNowTaskSlaService(serviceNowIntegrationServiceClient)
	} else {
		activeTaskSlaSvc = service.NewTaskSlaService(taskSlaRepo)
	}
	taskSlaHandler := handler.NewTaskSlaHandler(activeTaskSlaSvc)

	// The project SLA report reads the Postgres clocks, so it is switched off
	// (a 400 saying so) when SLA data is read from ServiceNow, like the task SLA
	// reads above. It is also switched off when the cases themselves are read
	// from ServiceNow (DATA_SOURCE=servicenow): the local project and case rows
	// can be incomplete then, and a report must not silently omit cases.
	var activeSlaReportSvc service.SlaReportService
	if cfg.SLADataSource == config.SLADataSourceServiceNow || cfg.DataSource == config.DataSourceServiceNow {
		activeSlaReportSvc = service.NewSlaReportUnsupportedService()
	} else {
		activeSlaReportSvc = service.NewSlaReportService(repository.NewSlaReportRepository(repository.NewScoped(db)))
	}
	slaReportHandler := handler.NewSlaReportHandler(activeSlaReportSvc)

	var snUserHandler *handler.SNUserHandler
	if cfg.DataSource == config.DataSourceServiceNow {
		snUserHandler = handler.NewSNUserHandler(snUserService)
	}

	// Tasks are a ServiceNow-only entity, but the routes are registered for both
	// data sources: with no handler the mux answers 404, while the OpenAPI spec
	// documents a 503 ErrorResponse for these paths. The Postgres stand-in
	// supplies that 503 -- same shape as caseService's ServiceNow-only tag
	// operations.
	var activeTaskSvc service.TaskService
	if cfg.DataSource == config.DataSourceServiceNow {
		activeTaskSvc = service.NewServiceNowTaskService(serviceNowIntegrationServiceClient)
	} else {
		activeTaskSvc = service.NewUnavailableTaskService()
	}
	taskHandler := handler.NewTaskHandler(activeTaskSvc)

	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", handler.HealthCheck)

	if salesforceEventHandler != nil {
		mux.HandleFunc("POST /salesforce/events", salesforceEventHandler.HandleEvent)
	}
	if acpReopenCheckHandler != nil {
		// The daily ACP reopen check, called by csm-scheduled-tasks: any
		// internal service credential (a client in M2M_CLIENT_IDS), as for
		// the team schedule reminders. A user token, internal or not, is
		// refused: the check writes to every ACP-suspended project and
		// queues emails.
		mux.HandleFunc("POST /acp/reopen-check", serviceOnly(accessSvc, acpReopenCheckHandler.Check))
	}
	if salesforcePartnerHandler != nil {
		mux.HandleFunc("POST /salesforce/accounts/{sfId}/refresh-partners", salesforcePartnerHandler.RefreshPartners)
	}
	if salesforceResyncHandler != nil {
		mux.HandleFunc("POST /salesforce/resync/preview", salesforceResyncHandler.Preview)
		mux.HandleFunc("POST /salesforce/resync/apply", salesforceResyncHandler.Apply)
	}
	if salesforceAccountRefreshHandler != nil {
		mux.HandleFunc("POST /salesforce/accounts/{sfId}/refresh", salesforceAccountRefreshHandler.Refresh)
	}
	if customerEngagementAllocationHandler != nil {
		mux.HandleFunc("POST /customer-engagements/allocation-events", customerEngagementAllocationHandler.ProcessAllocationEvent)
	}
	if engagementAllocationViewHandler != nil {
		mux.HandleFunc("POST /customer-engagements/allocations/search", engagementAllocationViewHandler.SearchAllocations)
		mux.HandleFunc("GET /customer-engagements/allocations/{id}", engagementAllocationViewHandler.GetAllocation)
		mux.HandleFunc("GET /customer-engagements/allocations/{id}/updates", engagementAllocationViewHandler.ListAllocationUpdates)
		mux.HandleFunc("POST /customer-engagements/allocations/{id}/updates", engagementAllocationViewHandler.CreateAllocationUpdate)
	}
	if onboardingStepHandler != nil {
		mux.HandleFunc("PUT /onboarding-steps/{membershipSfId}/{step}", onboardingStepHandler.UpsertOnboardingStep)
		mux.HandleFunc("GET /onboarding-steps/{membershipSfId}", onboardingStepHandler.GetOnboardingSteps)
		mux.HandleFunc("POST /onboarding-steps/search", onboardingStepHandler.SearchOnboardingSteps)
	}
	if storedAttachmentHandler != nil {
		mux.HandleFunc("POST /attachments/upload", storedAttachmentHandler.InitiateUpload)
		mux.HandleFunc("POST /attachments/upload/{id}/confirm", storedAttachmentHandler.ConfirmUpload)
		mux.HandleFunc("POST /attachments/delete", storedAttachmentHandler.DeleteAttachment)
		mux.HandleFunc("POST /attachments/uploads/cleanup", storedAttachmentHandler.CleanupUploads)
		// The portal backends hold the files: they ask which key to use and read.
		mux.HandleFunc("POST /attachments/upload/{id}/authorize", storedAttachmentHandler.AuthorizeUpload)
		mux.HandleFunc("POST /attachments/locate", storedAttachmentHandler.LocateAttachment)
		mux.HandleFunc("GET /attachments/inline/{id}/location", storedAttachmentHandler.InlineImageLocation)
		mux.HandleFunc("POST /attachments/inline/{id}/relocated", storedAttachmentHandler.InlineImageRelocated)
		mux.HandleFunc("POST /attachments/uploads/cleanup/acknowledge", storedAttachmentHandler.AcknowledgeOrphans)
	}

	// event_publish_failures, sla_clocks, scheduled_task_run and
	// alert_incident_mapping are not data-source specific, but all four are
	// Postgres-backed, and the database is optional when
	// DATA_SOURCE=servicenow — so unlike the role catalogue and team
	// registry below, these are registered only when a pool exists. With no
	// database they 404 rather than panicking on a nil pool.
	if eventPublishFailureHandler != nil {
		mux.HandleFunc("POST /event-publish-failures", eventPublishFailureHandler.CreateEventPublishFailure)
		mux.HandleFunc("POST /event-publish-failures/search", eventPublishFailureHandler.SearchEventPublishFailures)
		mux.HandleFunc("POST /event-publish-failures/{id}/resolve", eventPublishFailureHandler.ResolveEventPublishFailure)
	}
	if slaStatusHandler != nil {
		mux.HandleFunc("GET /sla-status", slaStatusHandler.SearchActiveSLAStatuses)
		mux.HandleFunc("GET /sla-status/clock-state", slaStatusHandler.GetClockState)
		mux.HandleFunc("POST /sla-engine/recalculate", slaStatusHandler.RequestRecalculation)
	}
	if caseSLARecalcHandler != nil {
		mux.HandleFunc("POST /cases/{id}/sla/recalculate", guardCaseID(caseSLARecalcHandler.RecalculatePauseTotals))
	}
	if slaDurationPolicyHandler != nil {
		mux.HandleFunc("GET /sla-duration-policy", slaDurationPolicyHandler.ListSLADurationPolicy)
	}
	if pendingVerificationHandler != nil {
		mux.HandleFunc("POST /pending-verifications", pendingVerificationHandler.CreatePendingVerification)
		mux.HandleFunc("POST /pending-verifications/search", pendingVerificationHandler.SearchPendingVerifications)
		mux.HandleFunc("PATCH /pending-verifications/{id}", pendingVerificationHandler.VerifyPendingVerification)
	}
	// Git internals: product discussion deliveries are taken in front of the customer
	// repository sync (newGithubDeliveryService). With the flag off this changes
	// nothing: the handler is the one built above, or none.
	// The SLA engine and the s_dip rule are built once and shared by the delivery
	// branch and the reconcile/backfill routes below; nil unless git internals is on.
	var gitInternalsSLA service.WorkItemSLAEngine
	var gitInternalsTagRule service.ProductDiscussionCaseTagRule
	if cfg.GitInternalsServed(db != nil) {
		activeCaseSvc = service.WithProductDiscussionSearch(activeCaseSvc, true)
		gitInternalsSLA = service.NewWorkItemSLAEngine(
			repository.NewSLAEngineRepository(repository.NewScoped(db), cfg.CSEngineerRole))
		gitInternalsTagRule = service.NewProductDiscussionCaseTagRule(
			repository.NewProductDiscussionCaseTagRepository(repository.NewScoped(db)), activeCaseSvc)
	}
	// Set only when the delivery front (git internals) is built: closePublishers waits for its
	// in-flight follow-ups. Nil with the flag off, so shutdown is unchanged then.
	var drainProductDiscussionFollowUps func(ctx context.Context) error
	if db != nil {
		if svc := newGithubDeliveryService(cfg, db, githubSync, func(p *service.ProductDiscussionDeliveries) {
			p.WithWorkItemSLA(gitInternalsSLA, gitInternalsTagRule)
			drainProductDiscussionFollowUps = p.DrainFollowUps
		}); svc != nil && svc != githubSync {
			githubDeliveryHandler = handler.NewGithubDeliveryHandler(svc, cfg.M2MClientIDs)
		}
	}
	if githubDeliveryHandler != nil {
		mux.HandleFunc("POST /github/deliveries", githubDeliveryHandler.Handle)
	}
	if githubServiceRequestHandler != nil {
		mux.HandleFunc("POST /github/service-requests", githubServiceRequestHandler.Create)
		mux.HandleFunc("PUT /github/service-requests/{owner}/{repository}/{issueNumber}/severity", githubServiceRequestHandler.SetSeverity)
	}

	if worklogReportHandler != nil {
		// internalOnly, not merely authenticated. The report names every
		// engineer, what they worked on and how long it took; a customer
		// token must never reach it.
		mux.HandleFunc("GET /reports/worklogs", internalOnly(accessSvc, worklogReportHandler.GetWorklogReport))
	}
	if queryHourHandler != nil {
		// internalOnly: the report names accounts, their owners and
		// what each has spent. A customer token must never reach it.
		mux.HandleFunc("GET /reports/query-hours", internalOnly(accessSvc, queryHourHandler.GetWeeklyReport))
		mux.HandleFunc("POST /query-hours/recompute", internalOnly(accessSvc, queryHourHandler.RecomputeQueryHours))
	}
	{
		mux.HandleFunc("POST /autoclosure/candidates", internalOnly(accessSvc, autoclosureHandler.FindCandidates))
		mux.HandleFunc("POST /autoclosure/cases/{id}/advance", internalOnly(accessSvc, autoclosureHandler.Advance))
	}
	if scheduledTaskRunHandler != nil {
		mux.HandleFunc("POST /scheduled-tasks/attempts", scheduledTaskRunHandler.AttemptScheduledTaskRun)
		mux.HandleFunc("PATCH /scheduled-tasks/attempts/{id}", scheduledTaskRunHandler.UpdateScheduledTaskRunAttempt)
		mux.HandleFunc("GET /scheduled-tasks/attempts", scheduledTaskRunHandler.ListScheduledTaskRuns)
		mux.HandleFunc("DELETE /scheduled-tasks/attempts", scheduledTaskRunHandler.DeleteScheduledTaskRuns)
	}
	if alertIncidentMappingHandler != nil {
		mux.HandleFunc("POST /alert-incident-mappings", alertIncidentMappingHandler.CreateAlertIncidentMapping)
		mux.HandleFunc("POST /alert-incident-mappings/lookup", alertIncidentMappingHandler.LookupAlertIncidentMappings)
	}
	if scheduleHandler != nil {
		mux.HandleFunc("GET /team-schedule/catalogue", scheduleHandler.GetScheduleCatalogue)
		mux.HandleFunc("POST /team-schedule/assignments/search", scheduleHandler.SearchScheduleAssignments)
		mux.HandleFunc("POST /team-schedule/absences/search", scheduleHandler.SearchScheduleAbsences)
		mux.HandleFunc("POST /team-schedule/engagement-allocations/search", scheduleHandler.SearchScheduleEngagementAllocations)
		mux.HandleFunc("GET /team-schedule/on-duty", scheduleHandler.GetScheduleOnDuty)
	}
	if publicHolidayHandler != nil {
		mux.HandleFunc("POST /team-schedule/public-holidays/search", publicHolidayHandler.SearchPublicHolidays)
		mux.HandleFunc("POST /team-schedule/public-holidays/refresh", serviceOnly(accessSvc, publicHolidayHandler.RefreshPublicHolidays))
	}
	if holidayAvailabilityHandler != nil {
		mux.HandleFunc("POST /team-schedule/holiday-availability/search", holidayAvailabilityHandler.SearchHolidayAvailability)
		mux.HandleFunc("PUT /team-schedule/holiday-availability/{teamKey}/{date}/confirmation", holidayAvailabilityHandler.ConfirmHolidayAvailability)
		mux.HandleFunc("DELETE /team-schedule/holiday-availability/{teamKey}/{date}/confirmation", holidayAvailabilityHandler.WithdrawHolidayAvailability)
		mux.HandleFunc("POST /team-schedule/holiday-availability/reminders/due", serviceOnly(accessSvc, holidayAvailabilityHandler.DueHolidayReminders))
		mux.HandleFunc("PUT /team-schedule/holiday-availability/reminders/{teamKey}/{date}/{stage}", serviceOnly(accessSvc, holidayAvailabilityHandler.RecordHolidayReminder))
	}
	if teamMemberHandler != nil {
		// Who holds which rank. The call-escalation ladder resolves four of its
		// five rungs from this, and the fifth by intersecting it with on-duty
		// above.
		mux.HandleFunc("GET /team-schedule/members", teamMemberHandler.GetTeamMembers)
	}
	if skillHandler != nil {
		// The catalogue: any internal caller reads it, a CSM admin edits it.
		mux.HandleFunc("GET /skills/levels", skillHandler.GetSkillLevels)
		mux.HandleFunc("GET /skills/categories", skillHandler.GetSkillCategories)
		mux.HandleFunc("POST /skills/search", skillHandler.SearchSkills)
		mux.HandleFunc("GET /skills/{id}", skillHandler.GetSkill)
		mux.HandleFunc("POST /skills", skillHandler.CreateSkill)
		mux.HandleFunc("PATCH /skills/{id}", skillHandler.UpdateSkill)
		// The caller's own profile. No person's id anywhere: it is the token's user.
		mux.HandleFunc("GET /skills/me", skillHandler.GetMySkills)
		mux.HandleFunc("POST /skills/me", skillHandler.AddMySkill)
		mux.HandleFunc("GET /skills/me/history", skillHandler.GetMySkillHistory)
		mux.HandleFunc("PUT /skills/me/{skillId}", skillHandler.SetMySkillLevel)
		mux.HandleFunc("DELETE /skills/me/{skillId}", skillHandler.RemoveMySkill)
		mux.HandleFunc("GET /skills/me/capabilities", skillHandler.GetMySkillCapabilities)
		// Categories: a catalogue manager.
		mux.HandleFunc("POST /skills/categories", skillHandler.CreateSkillCategory)
		mux.HandleFunc("PATCH /skills/categories/{id}", skillHandler.UpdateSkillCategory)
		// Skill requests: anyone asks; a request reviewer decides.
		mux.HandleFunc("POST /skills/requests/check", skillHandler.CheckSkillRequest)
		mux.HandleFunc("POST /skills/requests", skillHandler.CreateSkillRequest)
		mux.HandleFunc("GET /skills/requests/mine", skillHandler.ListMySkillRequests)
		mux.HandleFunc("POST /skills/requests/{id}/withdraw", skillHandler.WithdrawSkillRequest)
		mux.HandleFunc("POST /skills/requests/search", skillHandler.SearchSkillRequests)
		mux.HandleFunc("POST /skills/requests/{id}/approve", skillHandler.ApproveSkillRequest)
		mux.HandleFunc("POST /skills/requests/{id}/reject", skillHandler.RejectSkillRequest)
		// Everybody's skills: the directory capability.
		mux.HandleFunc("POST /skills/users/search", skillHandler.SearchUserSkills)
		mux.HandleFunc("POST /skills/directory/search", skillHandler.SearchSkillDirectory)
		mux.HandleFunc("GET /skills/users/{userId}", skillHandler.GetUserSkillProfile)
		mux.HandleFunc("GET /skills/users/{userId}/history", skillHandler.GetUserSkillHistory)
	}
	if pagingChainHandler != nil {
		// Who is on each tier of the CRE and SRE paging chains, what the caller
		// may change, and changing one membership. The service reads the team
		// from the row being changed, never from the request.
		mux.HandleFunc("GET /team-schedule/paging-chain", pagingChainHandler.GetPagingChain)
		mux.HandleFunc("PATCH /team-schedule/paging-chain/members/{membershipId}", pagingChainHandler.UpdatePagingMember)
		mux.HandleFunc("GET /team-schedule/paging-readiness", pagingChainHandler.GetPagingReadiness)
		// Paging-only phone numbers. The reads and the test-result report are
		// for csm-notification-service too; the service checks who may do what.
		mux.HandleFunc("GET /team-schedule/paging-contacts", pagingChainHandler.ListPagingContacts)
		mux.HandleFunc("PUT /team-schedule/paging-contacts/{userId}", pagingChainHandler.SetPagingPhone)
		mux.HandleFunc("DELETE /team-schedule/paging-contacts/{userId}", pagingChainHandler.DeletePagingPhone)
		mux.HandleFunc("POST /team-schedule/paging-contacts/{userId}/test", pagingChainHandler.RequestTestCall)
		mux.HandleFunc("PUT /team-schedule/paging-contacts/{userId}/test-result", pagingChainHandler.RecordTestResult)
	}
	if migrationCaseReportHandler != nil {
		// internalOnly: the scan names accounts, their owners and who is
		// assigned to each migration; a customer token must never reach it.
		mux.HandleFunc("GET /reports/migration-cases", internalOnly(accessSvc, migrationCaseReportHandler.GetMigrationCaseReport))
	}
	if deprecatedProductUsageReportHandler != nil {
		// internalOnly: the report names customers and their deployments.
		mux.HandleFunc("GET /reports/deprecated-product-usage", internalOnly(accessSvc, deprecatedProductUsageReportHandler.GetDeprecatedProductUsageReport))
	}
	if longOpenCaseReportHandler != nil {
		// internalOnly: the report names customers' cases and who is
		// assigned to each; a customer token must never reach it.
		mux.HandleFunc("GET /reports/long-open-cases", internalOnly(accessSvc, longOpenCaseReportHandler.GetLongOpenCaseReport))
	}
	if mttrReportHandler != nil {
		// internalOnly: an aggregate, but still an internal operational
		// metric with no per-project/customer scoping concept -- same
		// posture as the reports above.
		mux.HandleFunc("GET /reports/mttr", internalOnly(accessSvc, mttrReportHandler.GetMTTRReport))
	}
	if productRegressionReportHandler != nil {
		// internalOnly: the report names customers' cases and deployments; a
		// customer token must never reach it.
		mux.HandleFunc("GET /reports/product-regressions", internalOnly(accessSvc, productRegressionReportHandler.GetProductRegressionReport))
	}
	if wso2CloudRequestHandler != nil {
		// WSO2 Cloud tab requests (CSM portal): internal callers only.
		mux.HandleFunc("POST /wso2-cloud-requests", internalOnly(accessSvc, wso2CloudRequestHandler.CreateWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/search", internalOnly(accessSvc, wso2CloudRequestHandler.SearchWSO2CloudRequests))
		mux.HandleFunc("GET /wso2-cloud-requests/{id}", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/{id}/resolve", internalOnly(accessSvc, wso2CloudRequestHandler.ResolveWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/{id}/billing-account", internalOnly(accessSvc, wso2CloudRequestHandler.SetWSO2CloudRequestBillingAccount))
		mux.HandleFunc("DELETE /wso2-cloud-requests/{id}", internalOnly(accessSvc, wso2CloudRequestHandler.DeleteWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/{id}/claim", internalOnly(accessSvc, wso2CloudRequestHandler.ClaimWSO2CloudRequest))
		mux.HandleFunc("DELETE /wso2-cloud-requests/{id}/claim", internalOnly(accessSvc, wso2CloudRequestHandler.ReleaseWSO2CloudRequestClaim))
		mux.HandleFunc("GET /wso2-cloud-requests/{id}/salesforce-account", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudRequestSalesforceAccount))
		mux.HandleFunc("PUT /wso2-cloud-requests/{id}/salesforce-link", internalOnly(accessSvc, wso2CloudRequestHandler.PutWSO2CloudRequestSalesforceLink))
		mux.HandleFunc("GET /wso2-cloud/organizations/{orgId}/salesforce", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudOrganizationSalesforce))
		mux.HandleFunc("GET /wso2-cloud/salesforce-accounts/{accountId}", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudSalesforceAccount))
	}
	if wso2CloudMAUHandler != nil {
		// Counts only, no personal data. Written by a service credential (the scheduled tasks), read by internal callers.
		mux.HandleFunc("POST /wso2-cloud/monthly-active-users", serviceOnly(accessSvc, wso2CloudMAUHandler.RecordWSO2CloudMAU))
		mux.HandleFunc("GET /wso2-cloud/organizations/{orgId}/monthly-active-users", internalOnly(accessSvc, wso2CloudMAUHandler.GetWSO2CloudOrgMAU))
	}
	if eolProductUsageReportHandler != nil {
		// internalOnly: the report names customers and their deployments.
		mux.HandleFunc("GET /reports/eol-product-usage", internalOnly(accessSvc, eolProductUsageReportHandler.GetEolProductUsageReport))
	}
	if slaBreachReportHandler != nil {
		// internalOnly, same reasoning as the regression report above: the
		// report names customers' cases, accounts and assignees.
		mux.HandleFunc("GET /reports/sla-breaches", internalOnly(accessSvc, slaBreachReportHandler.GetSLABreachReport))
	}
	// Alert mute rules (Operations > Alert mute rules, migration 0278): Postgres only. On the
	// ServiceNow data source every route answers 400 (alert-core, through
	// csm-integration-service, then mutes nothing). internalOnly: the rules
	// name internal services and the staff who muted them.
	var alertMuteRuleHandler *handler.AlertMuteRuleHandler
	switch {
	case cfg.DataSource == config.DataSourceServiceNow:
		alertMuteRuleHandler = handler.NewAlertMuteRuleHandler(service.NewSNAlertMuteRuleService())
	case db != nil:
		alertMuteRuleHandler = handler.NewAlertMuteRuleHandler(service.NewAlertMuteRuleService(repository.NewAlertMuteRuleRepository(repository.NewScoped(db))))
	}
	if alertMuteRuleHandler != nil {
		mux.HandleFunc("POST /alert-mute-rules/search", internalOnly(accessSvc, alertMuteRuleHandler.SearchAlertMuteRules))
		mux.HandleFunc("GET /alert-mute-rules/active", internalOnly(accessSvc, alertMuteRuleHandler.GetActiveAlertMuteRules))
		mux.HandleFunc("GET /alert-mute-rules/{id}", internalOnly(accessSvc, alertMuteRuleHandler.GetAlertMuteRule))
		mux.HandleFunc("POST /alert-mute-rules", internalOnly(accessSvc, alertMuteRuleHandler.CreateAlertMuteRule))
		mux.HandleFunc("PATCH /alert-mute-rules/{id}", internalOnly(accessSvc, alertMuteRuleHandler.UpdateAlertMuteRule))
		mux.HandleFunc("POST /alert-mute-rules/{id}/extend", internalOnly(accessSvc, alertMuteRuleHandler.ExtendAlertMuteRule))
		mux.HandleFunc("POST /alert-mute-rules/{id}/end", internalOnly(accessSvc, alertMuteRuleHandler.EndAlertMuteRule))
		mux.HandleFunc("DELETE /alert-mute-rules/{id}", internalOnly(accessSvc, alertMuteRuleHandler.DeleteAlertMuteRule))
	}
	if runbookHandler != nil {
		// Runbooks (Operations > Runbooks): internal callers only.
		mux.HandleFunc("GET /runbooks", internalOnly(accessSvc, runbookHandler.ListRunbooks))
		mux.HandleFunc("POST /runbooks", internalOnly(accessSvc, runbookHandler.CreateRunbook))
		mux.HandleFunc("POST /runbooks/import", internalOnly(accessSvc, runbookHandler.ImportRunbooks))
		mux.HandleFunc("PUT /runbooks/{id}", internalOnly(accessSvc, runbookHandler.UpdateRunbook))
		mux.HandleFunc("DELETE /runbooks/{id}", internalOnly(accessSvc, runbookHandler.DeleteRunbook))
	}
	if productCatalogHandler != nil {
		// The rest of the products API: the catalogue.
		mux.HandleFunc("GET /products/{id}", productCatalogHandler.GetProduct)
		mux.HandleFunc("POST /products", productCatalogHandler.CreateProduct)
		mux.HandleFunc("PATCH /products/{id}", productCatalogHandler.UpdateProduct)
		mux.HandleFunc("POST /products/{id}/versions", productCatalogHandler.CreateProductVersions)
		mux.HandleFunc("POST /product-versions/search", productCatalogHandler.SearchAllProductVersions)
		mux.HandleFunc("GET /product-versions/{id}", productCatalogHandler.GetProductVersion)
		mux.HandleFunc("PATCH /product-versions/{id}", productCatalogHandler.UpdateProductVersion)
		mux.HandleFunc("POST /product-versions/{id}/retire", productCatalogHandler.RetireProductVersion)
		mux.HandleFunc("GET /release-lines", productCatalogHandler.ListReleaseLines)
		mux.HandleFunc("POST /release-lines", productCatalogHandler.CreateReleaseLine)
		mux.HandleFunc("PATCH /release-lines/{id}", productCatalogHandler.UpdateReleaseLine)
		mux.HandleFunc("POST /release-lines/{id}/retire", productCatalogHandler.RetireReleaseLine)
		mux.HandleFunc("GET /carbon-platform-history", productCatalogHandler.ListCarbonPlatformHistory)
		mux.HandleFunc("GET /carbon-kernel-releases", productCatalogHandler.ListCarbonKernelReleases)
	}
	if standardChangeHandler != nil {
		// Standard changes (Operations > Change requests > Standard changes): internal callers only.
		mux.HandleFunc("POST /standard-change-templates/search", internalOnly(accessSvc, standardChangeHandler.SearchTemplates))
		mux.HandleFunc("GET /standard-change-templates/{id}", internalOnly(accessSvc, standardChangeHandler.GetTemplate))
		mux.HandleFunc("GET /standard-change-templates/{id}/versions/{versionId}", internalOnly(accessSvc, standardChangeHandler.GetTemplateVersion))
		mux.HandleFunc("POST /standard-change-templates/{id}/suspend", internalOnly(accessSvc, standardChangeHandler.SuspendTemplate))
		mux.HandleFunc("POST /standard-change-templates/{id}/resume", internalOnly(accessSvc, standardChangeHandler.ResumeTemplate))
		mux.HandleFunc("POST /standard-change-templates/{id}/clear-review", internalOnly(accessSvc, standardChangeHandler.ClearTemplateReview))
		mux.HandleFunc("POST /standard-change-proposals", internalOnly(accessSvc, standardChangeHandler.CreateProposal))
		mux.HandleFunc("POST /standard-change-proposals/search", internalOnly(accessSvc, standardChangeHandler.SearchProposals))
		mux.HandleFunc("GET /standard-change-proposals/{id}", internalOnly(accessSvc, standardChangeHandler.GetProposal))
		mux.HandleFunc("PATCH /standard-change-proposals/{id}", internalOnly(accessSvc, standardChangeHandler.UpdateProposal))
		mux.HandleFunc("POST /standard-change-proposals/{id}/submit", internalOnly(accessSvc, standardChangeHandler.SubmitProposal))
		mux.HandleFunc("POST /standard-change-proposals/{id}/withdraw", internalOnly(accessSvc, standardChangeHandler.WithdrawProposal))
		mux.HandleFunc("POST /standard-change-proposals/{id}/decision", internalOnly(accessSvc, standardChangeHandler.DecideProposal))
	}
	if portalBannerHandler != nil {
		// Banners. GET /banners is the customer portal and always returns that
		// audience. The CSM read is internal. Manage and writes check the admin role.
		mux.HandleFunc("GET /banners", portalBannerHandler.ListCustomerBanners)
		mux.HandleFunc("GET /portal-banners", portalBannerHandler.ListCSMBanners)
		mux.HandleFunc("GET /portal-banners/manage", portalBannerHandler.ListAdminBanners)
		mux.HandleFunc("POST /portal-banners", portalBannerHandler.CreateBanner)
		mux.HandleFunc("PUT /portal-banners/{id}", portalBannerHandler.UpdateBanner)
	}
	if caseAlertSettingsHandler != nil {
		// Case Alerts settings: chat rooms, group routes and the other ladder
		// values. A room's webhook URL is write-only; the runtime read, with
		// the URLs opened, and the applied report are for
		// csm-notification-service's client only.
		mux.HandleFunc("GET /team-schedule/case-alerts/settings", caseAlertSettingsHandler.GetSettings)
		mux.HandleFunc("PUT /team-schedule/case-alerts/settings/rooms", caseAlertSettingsHandler.SaveRoom)
		mux.HandleFunc("PUT /team-schedule/case-alerts/settings/rooms/{roomId}/webhook", caseAlertSettingsHandler.SetWebhook)
		mux.HandleFunc("DELETE /team-schedule/case-alerts/settings/rooms/{roomId}", caseAlertSettingsHandler.DeleteRoom)
		mux.HandleFunc("POST /team-schedule/case-alerts/settings/rooms/{roomId}/test", caseAlertSettingsHandler.SendTestCard)
		mux.HandleFunc("PUT /team-schedule/case-alerts/settings/routes", caseAlertSettingsHandler.SaveRoute)
		mux.HandleFunc("DELETE /team-schedule/case-alerts/settings/routes/{routeId}", caseAlertSettingsHandler.DeleteRoute)
		mux.HandleFunc("PUT /team-schedule/case-alerts/settings/values", caseAlertSettingsHandler.SaveValues)
		mux.HandleFunc("DELETE /team-schedule/case-alerts/settings/values/{valueId}", caseAlertSettingsHandler.DeleteValue)
		mux.HandleFunc("GET /team-schedule/case-alerts/settings/runtime", caseAlertSettingsHandler.GetRuntime)
		mux.HandleFunc("PUT /team-schedule/case-alerts/settings/applied", caseAlertSettingsHandler.RecordApplied)
	}
	if scheduleHandler != nil {

		// Lead edit. Own team only -- the service reads the team from the row
		// being changed rather than from the request, so naming your own team
		// does not let you edit somebody else's slot.
		mux.HandleFunc("POST /team-schedule/assignments", scheduleHandler.CreateScheduleAssignment)
		mux.HandleFunc("PATCH /team-schedule/assignments/{id}", scheduleHandler.UpdateScheduleAssignment)
		mux.HandleFunc("DELETE /team-schedule/assignments/{id}", scheduleHandler.DeleteScheduleAssignment)
		mux.HandleFunc("GET /team-schedule/activity", scheduleHandler.GetScheduleActivity)
		mux.HandleFunc("GET /team-schedule/edit-markers", scheduleHandler.GetScheduleEditMarkers)
		mux.HandleFunc("GET /team-schedule/my-lead-teams", scheduleHandler.GetMyLeadTeams)
		mux.HandleFunc("POST /team-schedule/assignments/apply", scheduleHandler.ApplyScheduleRange)
		mux.HandleFunc("POST /team-schedule/absences/apply", scheduleHandler.ApplyScheduleAbsence)
		mux.HandleFunc("POST /team-schedule/engagement-allocations/dismiss", scheduleHandler.DismissScheduleEngagementAllocation)
		mux.HandleFunc("POST /team-schedule/rotas/{code}/import", scheduleHandler.ImportRota)
		mux.HandleFunc("DELETE /team-schedule/absences/{id}", scheduleHandler.DeleteScheduleAbsence)
		mux.HandleFunc("POST /team-schedule/absence-kinds", scheduleHandler.CreateScheduleAbsenceKind)
		mux.HandleFunc("DELETE /team-schedule/absence-kinds/{code}", scheduleHandler.DeleteScheduleAbsenceKind)
	}
	if caseEscalationAccessHandler != nil {
		// Who may de-escalate any case besides the case's team leads. The
		// service requires a CSM admin's user token for all three.
		mux.HandleFunc("GET /case-escalation-access/deescalators", caseEscalationAccessHandler.ListDeescalators)
		mux.HandleFunc("PUT /case-escalation-access/deescalators/{userId}", caseEscalationAccessHandler.GrantDeescalator)
		mux.HandleFunc("DELETE /case-escalation-access/deescalators/{userId}", caseEscalationAccessHandler.RevokeDeescalator)
	}
	if rotaAccessHandler != nil {
		// Who holds a rota admin role or marks a team's rota, and changing
		// that. The service decides who may: a CSM admin for rota admin, a
		// CSM admin or the family's rota admin for a team's marker.
		mux.HandleFunc("GET /team-schedule/rota-access", rotaAccessHandler.GetRotaAccess)
		mux.HandleFunc("PUT /team-schedule/rota-access/admins/{family}/{userId}", rotaAccessHandler.GrantRotaAdmin)
		mux.HandleFunc("DELETE /team-schedule/rota-access/admins/{family}/{userId}", rotaAccessHandler.RevokeRotaAdmin)
		mux.HandleFunc("PUT /team-schedule/rota-access/markers/{teamKey}/{userId}", rotaAccessHandler.GrantRotaMarker)
		mux.HandleFunc("DELETE /team-schedule/rota-access/markers/{teamKey}/{userId}", rotaAccessHandler.RevokeRotaMarker)
		// Who is on a team: the same people who name its markers, for the
		// teams of their own family.
		mux.HandleFunc("PUT /team-schedule/teams/{teamKey}/members/{userId}", rotaAccessHandler.AddTeamMember)
		mux.HandleFunc("DELETE /team-schedule/teams/{teamKey}/members/{userId}", rotaAccessHandler.RemoveTeamMember)
		// A member's role and alert tier, and moving them to another team:
		// CSM admin only (a rota admin is not enough).
		mux.HandleFunc("PATCH /team-schedule/teams/{teamKey}/members/{userId}", rotaAccessHandler.UpdateTeamMember)
		mux.HandleFunc("POST /team-schedule/teams/{teamKey}/members/{userId}/move", rotaAccessHandler.MoveTeamMember)
	}
	if scheduleReminderHandler != nil {
		mux.HandleFunc("GET /team-schedule/reminders/{family}/{kind}/{periodStart}", scheduleReminderHandler.GetReminder)
		mux.HandleFunc("PUT /team-schedule/reminders/{family}/{kind}/{periodStart}", scheduleReminderHandler.RecordReminder)
		mux.HandleFunc("GET /team-schedule/rota-admins/{family}", scheduleReminderHandler.GetRotaAdmins)
	}
	if rotaReminderSettingsHandler != nil {
		mux.HandleFunc("GET /team-schedule/reminder-settings/{family}", rotaReminderSettingsHandler.Get)
		mux.HandleFunc("PUT /team-schedule/reminder-settings/{family}", rotaReminderSettingsHandler.Save)
	}
	if rotaReminderRequestHandler != nil {
		mux.HandleFunc("POST /team-schedule/reminder-requests/{family}", rotaReminderRequestHandler.Create)
		mux.HandleFunc("GET /team-schedule/reminder-requests/{family}", rotaReminderRequestHandler.List)
		mux.HandleFunc("POST /team-schedule/reminder-requests/{family}/claim", rotaReminderRequestHandler.Claim)
		mux.HandleFunc("PUT /team-schedule/reminder-requests/{family}/{id}/result", rotaReminderRequestHandler.Report)
	}
	if rotaGenerateHandler != nil {
		// A lead of the rota (or its admin) works out a month from the
		// availability marked on the roster; dryRun previews it.
		mux.HandleFunc("POST /team-schedule/rotas/{code}/generate", rotaGenerateHandler.GenerateRotaMonth)
		// The TZ3 people each month was generated with: the Month roster lists
		// them under the night cover instead of under their team.
		mux.HandleFunc("GET /team-schedule/rotas/{code}/night-crew", rotaGenerateHandler.GetRotaNightCrew)
		// Switches the rota to Day/Night every day (as at a weekend) for a span, or back.
		mux.HandleFunc("PUT /team-schedule/rotas/{code}/special-rotation", rotaGenerateHandler.SetRotaSpecialRotation)
	}
	if announcementRequestHandler != nil {
		mux.HandleFunc("POST /announcement-requests", announcementRequestHandler.CreateAnnouncementRequest)
		mux.HandleFunc("GET /announcement-requests/{id}", announcementRequestHandler.GetAnnouncementRequest)
		mux.HandleFunc("POST /announcement-requests/search", announcementRequestHandler.SearchAnnouncementRequests)
		mux.HandleFunc("PATCH /announcement-requests/{id}", announcementRequestHandler.UpdateAnnouncementRequest)
		mux.HandleFunc("POST /announcement-requests/{id}/dry-run", announcementRequestHandler.RecordAnnouncementRequestDryRun)
		mux.HandleFunc("POST /announcement-requests/{id}/submit", announcementRequestHandler.SubmitAnnouncementRequest)
		mux.HandleFunc("POST /announcement-requests/{id}/approve", announcementRequestHandler.ApproveAnnouncementRequest)
		mux.HandleFunc("POST /announcement-requests/{id}/schedule", announcementRequestHandler.ScheduleAnnouncementRequest)
		mux.HandleFunc("POST /announcement-requests/{id}/auto-publish", announcementRequestHandler.AutoPublishAnnouncementRequest)
		mux.HandleFunc("POST /announcement-requests/{id}/publish", announcementRequestHandler.PublishAnnouncementRequest)
		mux.HandleFunc("POST /announcement-requests/{id}/updates", announcementRequestHandler.CreateAnnouncementRequestUpdate)
		mux.HandleFunc("GET /announcement-requests/{id}/updates", announcementRequestHandler.ListAnnouncementRequestUpdates)
		mux.HandleFunc("POST /announcement-requests/{id}/deliveries", announcementRequestHandler.RecordAnnouncementRequestDeliveries)
		mux.HandleFunc("GET /announcement-requests/{id}/deliveries", announcementRequestHandler.ListAnnouncementRequestDeliveries)
	}
	if customerHealthHandler != nil {
		// internalOnly: this is internal CSM risk-tracking data with no
		// row-level security of its own (customerHealthService holds no
		// accessSvc) and no customer-portal caller, the same posture as
		// sla/incident/incident_task/problem above -- see internalOnly's own
		// doc comment. Without it, any caller with a valid token (a
		// customer's included) could read or mutate another account's risks,
		// action items and comments by id.
		mux.HandleFunc("POST /projects/{id}/risk", internalOnly(accessSvc, customerHealthHandler.OpenProjectRisk))
		mux.HandleFunc("PUT /risks/{id}/close", internalOnly(accessSvc, customerHealthHandler.CloseProjectRisk))
		mux.HandleFunc("POST /projects/{id}/mark-healthy", internalOnly(accessSvc, customerHealthHandler.MarkProjectHealthy))
		mux.HandleFunc("POST /projects/{id}/revert-health", internalOnly(accessSvc, customerHealthHandler.RevertProjectHealth))
		mux.HandleFunc("GET /projects/{id}/risk-history", internalOnly(accessSvc, customerHealthHandler.GetProjectRiskHistory))
		mux.HandleFunc("GET /accounts/{id}/project-health-statuses", internalOnly(accessSvc, customerHealthHandler.GetAccountProjectHealthStatuses))
		mux.HandleFunc("GET /accounts/{id}/health-summary", internalOnly(accessSvc, customerHealthHandler.GetAccountHealthSummary))
		mux.HandleFunc("POST /accounts/health-summaries/search", internalOnly(accessSvc, customerHealthHandler.GetBatchAccountHealthSummaries))
		mux.HandleFunc("POST /accounts/by-health-status/search", internalOnly(accessSvc, customerHealthHandler.GetAccountsByHealthStatus))
		mux.HandleFunc("POST /accounts/{id}/init-health-tracking", internalOnly(accessSvc, customerHealthHandler.InitProjectHealthTracking))
		mux.HandleFunc("POST /risks/{id}/action-items", internalOnly(accessSvc, customerHealthHandler.CreateRiskActionItem))
		mux.HandleFunc("GET /risks/{id}/action-items", internalOnly(accessSvc, customerHealthHandler.GetActionItemsByRisk))
		mux.HandleFunc("PUT /action-items/{id}/status", internalOnly(accessSvc, customerHealthHandler.UpdateRiskActionItemStatus))
		mux.HandleFunc("PUT /action-items/{id}", internalOnly(accessSvc, customerHealthHandler.UpdateRiskActionItem))
		mux.HandleFunc("GET /accounts/{id}/action-items", internalOnly(accessSvc, customerHealthHandler.GetActionItemsByAccount))
		mux.HandleFunc("POST /action-items/{id}/comments", internalOnly(accessSvc, customerHealthHandler.CreateActionItemComment))
		mux.HandleFunc("GET /action-items/{id}/comments", internalOnly(accessSvc, customerHealthHandler.GetActionItemComments))
	}
	if savedFilterViewHandler != nil {
		mux.HandleFunc("GET /users/me/saved-filter-views", savedFilterViewHandler.List)
		mux.HandleFunc("PATCH /users/me/saved-filter-views", savedFilterViewHandler.Save)
		mux.HandleFunc("DELETE /users/me/saved-filter-views", savedFilterViewHandler.Delete)
		mux.HandleFunc("POST /users/me/saved-filter-views/reorder", savedFilterViewHandler.Reorder)
	}
	if customDashboardHandler != nil {
		// The caller's own saved dashboards (CSM portal My Dashboards).
		mux.HandleFunc("GET /users/me/dashboards", customDashboardHandler.List)
		mux.HandleFunc("GET /users/me/dashboards/{id}", customDashboardHandler.Get)
		mux.HandleFunc("PUT /users/me/dashboards/{id}", customDashboardHandler.Save)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}", customDashboardHandler.Delete)
	}
	if customDashboardShareHandler != nil {
		// Sharing the caller's saved dashboards (owner) and the ones shared
		// with the caller (recipient, view only).
		mux.HandleFunc("GET /users/me/dashboards/{id}/shares", customDashboardShareHandler.ListShares)
		mux.HandleFunc("PUT /users/me/dashboards/{id}/shares/{userId}", customDashboardShareHandler.AddShare)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}/shares/{userId}", customDashboardShareHandler.RemoveShare)
		mux.HandleFunc("GET /users/me/shared-dashboards", customDashboardShareHandler.ListSharedWithMe)
		mux.HandleFunc("GET /users/me/shared-dashboards/{id}", customDashboardShareHandler.GetSharedWithMe)
	}
	if customDashboardTeamShareHandler != nil {
		// Sharing the caller's saved dashboards with teams (owner); the
		// members read them through the shared-dashboards routes above.
		mux.HandleFunc("GET /users/me/dashboards/{id}/team-shares", customDashboardTeamShareHandler.ListTeamShares)
		mux.HandleFunc("PUT /users/me/dashboards/{id}/team-shares/{teamId}", customDashboardTeamShareHandler.AddTeamShare)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}/team-shares/{teamId}", customDashboardTeamShareHandler.RemoveTeamShare)
	}
	if customDashboardLinkHandler != nil {
		// Sharing the caller's saved dashboards by link (owner), and opening
		// a link (anyone internal); an opened dashboard is read through the
		// shared-dashboards routes above.
		mux.HandleFunc("GET /users/me/dashboards/{id}/link", customDashboardLinkHandler.GetLink)
		mux.HandleFunc("PUT /users/me/dashboards/{id}/link", customDashboardLinkHandler.EnableLink)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}/link", customDashboardLinkHandler.DisableLink)
		mux.HandleFunc("POST /users/me/shared-dashboards/link", customDashboardLinkHandler.OpenLink)
	}

	if membershipRegistrationHandler != nil {
		mux.HandleFunc("POST /users/me/memberships/register", membershipRegistrationHandler.RegisterInvitedMemberships)
	}

	if snUserHandler != nil {
		mux.HandleFunc("GET /users/{id}", snUserHandler.GetUser)
		mux.HandleFunc("GET /users/me", snUserHandler.GetMe)
		mux.HandleFunc("PATCH /users/me", snUserHandler.PatchMe)
		mux.HandleFunc("POST /users/search", snUserHandler.SearchUsers)
	} else {
		mux.HandleFunc("GET /users/{id}", userHandler.GetUser)
		mux.HandleFunc("GET /users/me", userHandler.GetMe)
		mux.HandleFunc("PATCH /users/me", userHandler.PatchMe)
		mux.HandleFunc("POST /users/search", userHandler.SearchUsers)
		mux.HandleFunc("POST /users/by-ids", userHandler.GetUsersByIDs)
		mux.HandleFunc("POST /users", userHandler.CreateUser)
		mux.HandleFunc("PATCH /users/{id}", userHandler.UpdateUser)
	}
	if snAccountHandler != nil {
		mux.HandleFunc("GET /accounts/{id}", internalOnly(accessSvc, snAccountHandler.GetAccount))
		mux.HandleFunc("POST /accounts/search", internalOnly(accessSvc, snAccountHandler.SearchAccounts))
		mux.HandleFunc("GET /accounts/{id}/health-detail", internalOnly(accessSvc, snAccountHandler.GetAccountHealthDetail))
	} else {
		mux.HandleFunc("GET /accounts/{id}", internalOnly(accessSvc, accountHandler.GetAccount))
		mux.HandleFunc("POST /accounts/search", internalOnly(accessSvc, accountHandler.SearchAccounts))
		mux.HandleFunc("PATCH /accounts/{id}", internalOnly(accessSvc, accountHandler.PatchAccountTeams))
		mux.HandleFunc("GET /accounts/{id}/health-detail", internalOnly(accessSvc, accountHandler.GetAccountHealthDetail))
	}
	if teamHandler != nil {
		mux.HandleFunc("GET /teams/{id}/members", teamHandler.GetTeamMembers)
		mux.HandleFunc("POST /teams/search", teamHandler.SearchTeams)
		mux.HandleFunc("GET /teams/chat-webhooks", teamHandler.ListChatWebhooks)
		mux.HandleFunc("GET /teams/group-emails", teamHandler.ListGroupEmails)
		mux.HandleFunc("GET /teams/{id}", teamHandler.GetTeam)
		mux.HandleFunc("PATCH /teams/{id}", teamHandler.UpdateTeam)
		mux.HandleFunc("POST /teams/{id}/lead", teamHandler.AssignLead)
	}
	mux.HandleFunc("POST /accounts/{id}/contacts/search", internalOnly(accessSvc, accountContactHandler.SearchAccountContacts))
	if opportunityHandler != nil {
		mux.HandleFunc("POST /opportunities/search", opportunityHandler.SearchOpportunities)
		mux.HandleFunc("GET /opportunities/{id}", opportunityHandler.GetOpportunity)
	}
	if invoiceHandler != nil {
		mux.HandleFunc("POST /invoices/search", invoiceHandler.SearchInvoices)
		mux.HandleFunc("GET /invoices/{id}", invoiceHandler.GetInvoice)
	}
	if projectOpportunityLinkHandler != nil {
		mux.HandleFunc("POST /project-opportunity-links/search", projectOpportunityLinkHandler.SearchProjectOpportunityLinks)
	}
	mux.HandleFunc("GET /projects/{id}", projectHandler.GetProject)
	mux.HandleFunc("POST /projects/search", projectHandler.SearchProjects)
	// Counts per onboarding owner / status / region for dashboard widgets; the
	// project table is Postgres, so the legacy data source has no aggregate.
	if cfg.DataSource != config.DataSourceServiceNow && db != nil {
		projectAggregateHandler := handler.NewProjectAggregateHandler(service.NewProjectAggregateService(repository.NewProjectAggregateRepository(repository.NewScoped(db)), accessSvc))
		mux.HandleFunc("POST /projects/aggregate", projectAggregateHandler.AggregateProjects)
	}
	// Product-consumption provisioning state, internal callers only: the status
	// carries the project's client secret and HMAC secret keys, and the update
	// replaces them. The caller is the subscription service (its client id in
	// M2M_CLIENT_IDS); customers reach provisioning only through it.
	mux.HandleFunc("GET /projects/{id}/consumption/status", internalOnly(accessSvc, projectConsumptionHandler.GetProjectConsumptionStatus))
	mux.HandleFunc("POST /projects/{id}/consumption/status", internalOnly(accessSvc, projectConsumptionHandler.GetProjectConsumptionStatus))
	mux.HandleFunc("PATCH /projects/{id}/consumption", internalOnly(accessSvc, projectConsumptionHandler.UpdateProjectConsumption))
	mux.HandleFunc("POST /projects/{id}/consumption", internalOnly(accessSvc, projectConsumptionHandler.UpdateProjectConsumption))
	mux.HandleFunc("POST /projects/{id}/contacts/search", projectMemberOnly(accessSvc, projectContactHandler.SearchProjectContacts))
	mux.HandleFunc("GET /projects/{id}/contacts/{contactId}", projectMemberOnly(accessSvc, projectContactHandler.GetProjectContact))
	if projectMembershipHandler != nil {
		// Beside the search and get above, in the same namespace. {email}
		// keys a membership; {contactId} on the GET above is a user id, and
		// the two never collide because the methods differ.
		mux.HandleFunc("POST /projects/{id}/contacts", projectMembershipHandler.InviteProjectContact)
		// The invitation's dry run. The literal "validate" segment wins over
		// {email} by specificity, and no POST is registered on {email} anyway.
		mux.HandleFunc("POST /projects/{id}/contacts/validate", projectMembershipHandler.ValidateProjectContact)
		mux.HandleFunc("PATCH /projects/{id}/contacts/{email}", projectMembershipHandler.UpdateProjectContactRoles)
		mux.HandleFunc("DELETE /projects/{id}/contacts/{email}", projectMembershipHandler.DeactivateProjectContact)
		mux.HandleFunc("POST /projects/{id}/contacts/{email}/resend-invitation", projectMembershipHandler.ResendProjectContactInvitation)
	}
	mux.HandleFunc("PATCH /projects/{id}", projectUpdateHandler.UpdateProject)
	mux.HandleFunc("GET /projects/{id}/metadata", projectMetadataHandler.GetProjectMetadata)
	mux.HandleFunc("GET /projects/{id}/cases/stats", projectCaseStatsHandler.GetProjectCaseStats)
	mux.HandleFunc("GET /projects/{id}/stats", projectStatsHandler.GetProjectStats)
	mux.HandleFunc("GET /projects/{id}/conversations/stats", projectStatsHandler.GetProjectConversationStats)
	mux.HandleFunc("GET /projects/{id}/deployments/stats", projectStatsHandler.GetProjectDeploymentStats)
	mux.HandleFunc("GET /projects/{id}/time-cards/stats", projectStatsHandler.GetProjectTimeCardStats)
	mux.HandleFunc("GET /projects/{id}/time-cards/report", projectStatsHandler.GetProjectTimeCardReport)
	mux.HandleFunc("GET /projects/{id}/change-requests/stats", projectStatsHandler.GetProjectChangeRequestStats)
	if snProductHandler != nil {
		mux.HandleFunc("POST /products/search", snProductHandler.SearchProducts)
	} else {
		mux.HandleFunc("POST /products/search", productHandler.SearchProducts)
	}
	if snProductVersionHandler != nil {
		mux.HandleFunc("POST /products/{id}/versions/search", snProductVersionHandler.SearchProductVersions)
	} else if productVersionHandler != nil {
		mux.HandleFunc("POST /products/{id}/versions/search", productVersionHandler.SearchProductVersions)
	}
	// Always Postgres, including when products themselves are read from
	// ServiceNow. The literal path does not collide with /products/{id}.
	if db != nil {
		productRepoMappingHandler := handler.NewProductRepoMappingHandler(
			service.NewProductRepoMappingService(repository.NewProductRepoMappingRepository(db))).WithInternalFieldsFor(accessSvc)
		mux.HandleFunc("GET /products/github-repo", productRepoMappingHandler.Get)
	}
	mux.HandleFunc("POST /deployments", deploymentHandler.CreateDeployment)
	mux.HandleFunc("POST /deployments/search", deploymentHandler.SearchDeployments)
	mux.HandleFunc("PATCH /deployments/{id}", deploymentHandler.PatchDeployment)
	if deploymentAirGapHandler != nil {
		// internalOnly: the flag decides what licence a customer's products get, so
		// only WSO2 staff (or an internal service acting for them) may change it.
		mux.HandleFunc("PUT /deployments/{id}/air-gapped", internalOnly(accessSvc, deploymentAirGapHandler.SetAirGapped))
	}
	mux.HandleFunc("POST /deployed-products", deployedProductHandler.CreateDeployedProduct)
	mux.HandleFunc("POST /deployed-products/search", deployedProductHandler.SearchDeployedProducts)
	mux.HandleFunc("POST /deployed-products/projects/search", deployedProductHandler.SearchProjectsByProductVersion)
	mux.HandleFunc("PATCH /deployed-products/{id}", deployedProductHandler.PatchDeployedProduct)
	mux.HandleFunc("POST /deployed-products/{id}/metrics/search", deployedProductHandler.SearchDeployedProductMetrics)
	mux.HandleFunc("POST /deployed-products/{id}/metrics/usage-counts/search", deployedProductHandler.SearchDeployedProductUsageCounts)
	// Not wrapped: GetCaseByID itself answers only the case-like types (404 otherwise).
	mux.HandleFunc("GET /cases/{id}", caseHandler.GetCase)
	mux.HandleFunc("PATCH /cases/{id}", guardCaseID(caseHandler.PatchCase))
	mux.HandleFunc("POST /cases", caseHandler.CreateCase)
	mux.HandleFunc("POST /cases/search", caseHandler.SearchCases)
	// One-shot read of every announcement case for the CSM announcement
	// registry (it groups the whole set, so paging 50 at a time through
	// /cases/search was ~100 slow queries). Postgres-backed case data only;
	// where this route is absent the registry falls back to paging
	// /cases/search. Internal callers only.
	if cfg.DataSource != config.DataSourceServiceNow {
		announcementRegistryHandler := handler.NewAnnouncementRegistryHandler(
			service.NewAnnouncementRegistryService(repository.NewAnnouncementRegistryRepository(repository.NewScoped(db)), accessSvc))
		mux.HandleFunc("POST /announcements/registry/cases", internalOnly(accessSvc, announcementRegistryHandler.SearchRegistryCases))
		// The registry list itself: the same announcements grouped into
		// batches, ordered and paged in SQL, so no row cap applies. Replaces
		// the one-shot read above for the registry list. Internal callers only.
		mux.HandleFunc("POST /announcements/registry/rows", internalOnly(accessSvc, announcementRegistryHandler.SearchRegistryRows))
	}
	mux.HandleFunc("POST /cases/aggregate", caseHandler.AggregateCases)
	mux.HandleFunc("POST /cases/volume-trend", caseHandler.CaseVolumeTrend)
	mux.HandleFunc("POST /cases/feedback/search", feedbackHandler.SearchFeedback)
	mux.HandleFunc("POST /cases/feedback/aggregate", feedbackHandler.AggregateFeedback)
	mux.HandleFunc("POST /cases/{id}/comments", guardCaseID(caseHandler.CreateCaseComment))
	mux.HandleFunc("POST /cases/{id}/comments/search", guardCaseID(caseHandler.SearchCaseComments))
	mux.HandleFunc("POST /cases/{id}/activities/search", guardCaseID(caseHandler.SearchCaseActivities))
	// Attachment metadata is listed from PostgreSQL only. The files are in Azure
	// Blob Storage and are read and written through the stored-attachment routes
	// registered above.
	mux.HandleFunc("POST /attachments/search", caseHandler.SearchCaseAttachments)
	mux.HandleFunc("GET /cases/{id}/feedback", guardCaseID(caseHandler.GetCaseFeedback))
	mux.HandleFunc("POST /cases/{id}/feedback", guardCaseID(caseHandler.SubmitCaseFeedback))
	mux.HandleFunc("POST /cases/{id}/tags", guardCaseID(caseHandler.AddCaseTag))
	mux.HandleFunc("DELETE /cases/{id}/tags/{tagId}", guardCaseID(caseHandler.RemoveCaseTag))
	// Internal callers through the CSM portal backend only: checked by
	// LogCollectionService, as CaseSLARecalcService does for its route.
	mux.HandleFunc("POST /cases/{id}/log-collection", guardCaseID(logCollectionHandler.Start))
	mux.HandleFunc("DELETE /cases/{id}/log-collection", guardCaseID(logCollectionHandler.Purge))
	mux.HandleFunc("POST /tags/search", caseHandler.SearchTags)
	// Deprecated: the query-parameter form of tag search, kept for one release
	// so callers can be rolled out independently of this service. Remove it
	// (and CaseHandler.SearchTagsQuery) once they are all on the POST.
	//nolint:staticcheck // SA1019: intentional one-release compatibility route; remove with the handler.
	mux.HandleFunc("GET /tags/search", caseHandler.SearchTagsQuery)
	// KB routes are only registered when db != nil (see the KB handler
	// construction above) -- matches the eventPublishFailureHandler
	// pattern below: referencing a method on a nil handler here would
	// panic at server startup, before any request ever arrives.
	if kbArticleHandler != nil {
		mux.HandleFunc("POST /kb-articles", kbArticleHandler.CreateKBArticle)
		mux.HandleFunc("GET /kb-articles/{id}", kbArticleHandler.GetKBArticle)
		mux.HandleFunc("POST /kb-articles/search", kbArticleHandler.SearchKBArticles)
		mux.HandleFunc("PATCH /kb-articles/{id}/state", kbArticleHandler.PatchKBArticleState)
		mux.HandleFunc("POST /kb-manager-users/search", kbManagerUserHandler.SearchKBManagerUsers)
		mux.HandleFunc("POST /kb-manager-users", kbManagerUserHandler.CreateKBManagerUser)
		mux.HandleFunc("DELETE /kb-manager-users", kbManagerUserHandler.DeleteKBManagerUser)
		mux.HandleFunc("POST /kb-manager-groups/search", kbManagerGroupHandler.SearchKBManagerGroups)
		mux.HandleFunc("POST /kb-manager-groups", kbManagerGroupHandler.CreateKBManagerGroup)
		mux.HandleFunc("DELETE /kb-manager-groups", kbManagerGroupHandler.DeleteKBManagerGroup)
		mux.HandleFunc("PATCH /kb-articles/{id}", kbArticleHandler.PatchKBArticleContent)
		mux.HandleFunc("GET /knowledge-bases", knowledgeBaseHandler.ListKnowledgeBases)
		mux.HandleFunc("POST /knowledge-bases", knowledgeBaseHandler.CreateKnowledgeBase)
		mux.HandleFunc("PATCH /knowledge-bases/{id}", knowledgeBaseHandler.UpdateKnowledgeBaseName)
		mux.HandleFunc("PATCH /knowledge-bases/{id}/active", knowledgeBaseHandler.SetKnowledgeBaseActive)
		mux.HandleFunc("DELETE /kb-articles/{id}", kbArticleHandler.DeleteKBArticle)
		mux.HandleFunc("GET /kb-articles/{id}/history", kbArticleHandler.ListKBArticleHistory)
	}

	mux.HandleFunc("POST /call-requests", callRequestHandler.CreateCallRequest)
	mux.HandleFunc("POST /call-requests/search", callRequestHandler.SearchCallRequests)
	mux.HandleFunc("POST /call-requests/search-all", callRequestHandler.SearchAllCallRequests)
	mux.HandleFunc("PATCH /call-requests/{id}", callRequestHandler.PatchCallRequest)

	if caseGithubIssueHandler != nil {
		mux.HandleFunc("POST /cases/{id}/github-issues", guardCaseID(caseGithubIssueHandler.CreateCaseGithubIssue))
	}

	// Git internals (GIT_INTERNALS_ENABLED): files a case's GitHub issue through the
	// engineering entity and registers its internal counterpart, a product discussion.
	// Off by default; the route is not registered at all unless the gate, the
	// engineering entity base URL and a Postgres-served case database are all there.
	// internalOnly: a product discussion is WSO2-internal. It is a sibling of the route
	// above, which is untouched.
	if cfg.GitInternalsServed(db != nil) {
		engineeringClient := engineeringentity.New(cfg.EngineeringEntityBaseURL, engineeringentity.ClientCredentialsConfig{
			TokenURL:     cfg.EngineeringEntityTokenURL,
			ClientID:     cfg.EngineeringEntityClientID,
			ClientSecret: cfg.EngineeringEntityClientSecret,
			Scopes:       cfg.EngineeringEntityScopes,
		})
		if !engineeringClient.AuthEnabled() {
			slog.Warn("git internals: ENGINEERING_ENTITY_TOKEN_URL, ENGINEERING_ENTITY_CLIENT_ID and ENGINEERING_ENTITY_CLIENT_SECRET are not set; calls to the engineering entity carry no Authorization header (fine for a local engineering entity, not for Choreo)")
		}
		// s_dip ("waiting on a product team") follows the case's linked product discussions;
		// it adds and removes the tag through the same case service.
		productCaseTagRule := gitInternalsTagRule
		productWorkItemSvc := service.WithProductWorkItemPortalBaseURL(service.WithProductWorkItemSLA(service.WithProductCaseTagRule(service.NewProductWorkItemService(
			engineeringClient,
			repository.NewProductWorkItemRepository(repository.NewScoped(db)),
			repository.NewProductRepoMappingRepository(db),
			activeCaseSvc, // the service POST /cases/{id}/comments and /tags use (dual-write aware)
			accessSvc), productCaseTagRule), gitInternalsSLA), cfg.CSMPortalBaseURL)
		productWorkItemHandler := handler.NewProductWorkItemHandler(productWorkItemSvc)
		mux.HandleFunc("POST /cases/{id}/product-work-items", internalOnly(accessSvc, productWorkItemHandler.CreateProductWorkItem))
		// Reads, manual link and unlink of product discussions (internal callers only).
		productDiscussionHandler := handler.NewProductDiscussionHandler(service.WithProductDiscussionLinkEffects(service.WithProductDiscussionPortalBaseURL(service.WithProductDiscussionSLA(service.WithProductDiscussionCaseTagRule(service.WithProductDiscussionBotLogins(service.NewProductDiscussionService(
			engineeringClient, repository.NewProductDiscussionRepository(repository.NewScoped(db)), accessSvc), cfg.GitInternalsBotLogins), productCaseTagRule), gitInternalsSLA), cfg.CSMPortalBaseURL),
			activeCaseSvc, repository.NewGitHubCommandRepository(repository.NewScoped(db))))
		mux.HandleFunc("GET /cases/{id}/product-work-items", internalOnly(accessSvc, productDiscussionHandler.ListCaseProductWorkItems))
		mux.HandleFunc("POST /cases/{id}/product-work-items/links", internalOnly(accessSvc, productDiscussionHandler.LinkProductWorkItem))
		mux.HandleFunc("DELETE /cases/{id}/product-work-items/{workItemId}/link", internalOnly(accessSvc, productDiscussionHandler.UnlinkProductWorkItem))
		mux.HandleFunc("GET /product-work-items/{id}", internalOnly(accessSvc, productDiscussionHandler.GetProductWorkItem))
		// Streams a GitHub image shown in a discussion (internal callers only).
		// The same content service backs both: its cache serves the asset check too.
		productDiscussionContentSvc := service.NewProductDiscussionContentService(
			engineeringClient, repository.NewProductDiscussionContentRepository(repository.NewScoped(db)), accessSvc, cfg.GitInternalsContentCacheTTL)
		mux.HandleFunc("GET /product-work-items/{id}/content", internalOnly(accessSvc, handler.NewProductDiscussionContentHandler(productDiscussionContentSvc).GetProductWorkItemContent))
		productDiscussionAssetHandler := handler.NewProductDiscussionAssetHandler(service.NewProductDiscussionAssetServiceWithContent(
			engineeringClient, repository.NewProductDiscussionRepository(repository.NewScoped(db)), accessSvc, productDiscussionContentSvc))
		mux.HandleFunc("GET /product-work-items/{id}/github-assets", internalOnly(accessSvc, productDiscussionAssetHandler.GetGitHubAsset))
		mux.HandleFunc("POST /product-work-items/search", internalOnly(accessSvc, productDiscussionHandler.SearchProductWorkItems))
		// Write-back: queued for GitHub (202); the worker started in cmd/api delivers.
		productDiscussionWriteHandler := handler.NewProductDiscussionWriteHandler(service.NewProductDiscussionWriteService(
			repository.NewGitHubCommandRepository(repository.NewScoped(db)), accessSvc))
		// Dashboard and reports for leads (phase 4): internal callers only, read-only.
		// "/product-work-items/dashboard" is a literal, so it wins over "/product-work-items/{id}".
		productDashboardHandler := handler.NewProductDiscussionDashboardHandler(service.NewProductDiscussionDashboardService(
			repository.NewProductDiscussionDashboardRepository(repository.NewScoped(db)), nil))
		mux.HandleFunc("GET /product-work-items/dashboard", internalOnly(accessSvc, productDashboardHandler.GetDashboard))
		mux.HandleFunc("GET /reports/product-discussions", internalOnly(accessSvc, productDashboardHandler.GetReport))
		mux.HandleFunc("GET /reports/product-discussions/recipients", internalOnly(accessSvc, productDashboardHandler.GetRecipients))
		// Product-lead dashboard: three internal reads and the scheduler's daily snapshot. The
		// literals win over "/product-work-items/{id}" like "/product-work-items/dashboard".
		productLeadHandler := handler.NewProductLeadDashboardHandler(service.NewProductLeadDashboardService(
			repository.NewProductDiscussionDashboardRepository(repository.NewScoped(db)),
			repository.NewProductLeadDashboardRepository(repository.NewScoped(db)), nil, cfg.GitInternalsLeadDashboardCacheTTL))
		mux.HandleFunc("GET /product-work-items/lead-dashboard", internalOnly(accessSvc, productLeadHandler.GetOverview))
		mux.HandleFunc("GET /product-work-items/lead-dashboard/timeseries", internalOnly(accessSvc, productLeadHandler.GetTimeseries))
		mux.HandleFunc("GET /product-work-items/lead-dashboard/items", internalOnly(accessSvc, productLeadHandler.GetItems))
		mux.HandleFunc("POST /product-work-items/sla-snapshots", serviceOnly(accessSvc, productLeadHandler.WriteSnapshot))
		mux.HandleFunc("POST /product-work-items/{id}/comments", internalOnly(accessSvc, productDiscussionWriteHandler.AddComment))
		mux.HandleFunc("POST /product-work-items/{id}/board-status", internalOnly(accessSvc, productDiscussionWriteHandler.SetBoardStatus))
		mux.HandleFunc("POST /product-work-items/{id}/close", internalOnly(accessSvc, productDiscussionWriteHandler.CloseProductWorkItem))
		mux.HandleFunc("POST /product-work-items/{id}/commands/{commandId}/retry", internalOnly(accessSvc, productDiscussionWriteHandler.RetryCommand))
		// Reconciliation and backfill: an internal service credential only (the daily
		// scheduled task, an operator's service client); a user token is refused,
		// since each call writes to every linked issue or creates work items.
		productDiscussionSyncHandler := handler.NewProductDiscussionSyncHandler(service.WithProductCreationRecovery(service.WithWorkItemSLA(service.NewProductDiscussionSyncService(
			engineeringClient, repository.NewProductDiscussionReconcileRepository(repository.NewScoped(db)), cfg.GitInternalsBotLogins),
			gitInternalsSLA, gitInternalsTagRule), service.AsProductCreationRecovery(productWorkItemSvc)))
		mux.HandleFunc("POST /product-work-items/reconcile", serviceOnly(accessSvc, productDiscussionSyncHandler.Reconcile))
		mux.HandleFunc("POST /product-work-items/backfill", serviceOnly(accessSvc, productDiscussionSyncHandler.Backfill))
		// Asks GitHub to deliver again the failed webhook deliveries about product
		// discussions (GIT_INTERNALS_WEBHOOK_HOOKS; "not_configured" while it is empty).
		productWebhookRedeliveryHandler := handler.NewProductWebhookRedeliveryHandler(service.NewProductWebhookRedeliveryService(
			engineeringClient, repository.NewProductWebhookRedeliveryRepository(repository.NewScoped(db)), cfg.WebhookHooks()))
		mux.HandleFunc("POST /product-work-items/webhook-redeliveries", serviceOnly(accessSvc, productWebhookRedeliveryHandler.Redeliver))
	}

	mux.HandleFunc("GET /cases/{id}/escalations", guardCaseID(caseEscalationHandler.SearchCaseEscalations))
	mux.HandleFunc("POST /cases/{id}/escalations", guardCaseID(caseEscalationHandler.CreateCaseEscalation))

	// internalOnly: migration 0145's change_request_write_internal_only RLS
	// policy only ever permits an internal caller to INSERT into
	// change_request (the optional projectId on CreateChangeRequestRequest is
	// the customer project the change is raised for, not the creator's own
	// membership) -- same posture already established
	// for POST /incidents and POST /problems below. A non-internal caller
	// reaching changeRequestService.CreateChangeRequest's plain-Postgres
	// path would otherwise fail the RLS check with a raw 42501 (mapped to a
	// clean NotFoundError, but still a request that was never going to
	// succeed) -- gating here rejects it before any write is attempted.
	mux.HandleFunc("POST /change-requests", internalOnly(accessSvc, changeRequestHandler.CreateChangeRequest))
	mux.HandleFunc("POST /change-requests/search", changeRequestHandler.SearchChangeRequests)
	mux.HandleFunc("POST /change-requests/aggregate", changeRequestHandler.AggregateChangeRequests)
	// Internal callers only: the response lists a project's deployments and its
	// registered customer contacts by project id, which an external caller must
	// not be able to enumerate for projects they are not a member of.
	mux.HandleFunc("POST /change-requests/link-options", internalOnly(accessSvc, changeRequestHandler.GetChangeRequestLinkOptions))
	mux.HandleFunc("GET /change-requests/{id}", changeRequestHandler.GetChangeRequest)
	mux.HandleFunc("PATCH /change-requests/{id}", changeRequestHandler.PatchChangeRequest)
	mux.HandleFunc("GET /change-requests/{id}/approvals", changeRequestHandler.GetChangeRequestApprovals)
	mux.HandleFunc("POST /change-requests/{id}/approvals/decision", changeRequestHandler.DecideChangeRequestApproval)

	mux.HandleFunc("POST /time-cards/search", timeCardHandler.SearchTimeCards)
	// Read-only, so open to the same callers as the search (RLS scopes both).
	mux.HandleFunc("POST /time-cards/aggregate", timeCardHandler.AggregateTimeCards)
	// Time cards are logged, edited and deleted by internal staff only;
	// customers can read them (the two search routes) but never write. The
	// gate makes that a property of entity-service itself rather than of
	// whichever caller happens to sit in front of it. It costs no extra
	// query: callerIdentityMiddleware has already resolved the caller's scope
	// and internalOnly reads it back from the request context.
	mux.HandleFunc("POST /time-cards", internalOnly(accessSvc, timeCardHandler.CreateTimeCard))
	mux.HandleFunc("PATCH /time-cards/{id}", internalOnly(accessSvc, timeCardHandler.UpdateTimeCard))
	mux.HandleFunc("POST /cases/time-cards/search", timeCardHandler.SearchCaseTimeCards)
	mux.HandleFunc("DELETE /time-cards/{id}", internalOnly(accessSvc, timeCardHandler.DeleteTimeCard))

	mux.HandleFunc("POST /catalogs/search", catalogHandler.SearchCatalogs)
	mux.HandleFunc("GET /catalogs/{catalogId}/items/{catalogItemId}/variables", catalogHandler.GetCatalogItemVariables)

	mux.HandleFunc("POST /products/vulnerabilities/search", productVulnerabilityHandler.SearchProductVulnerabilities)
	mux.HandleFunc("GET /products/vulnerabilities/{id}", productVulnerabilityHandler.GetProductVulnerability)
	mux.HandleFunc("GET /products/vulnerabilities/meta", productVulnerabilityHandler.GetVulnerabilityMeta)
	mux.HandleFunc("POST /products/vulnerabilities/sync", productVulnerabilityHandler.SyncProductVulnerabilities)

	mux.HandleFunc("POST /services/search", itServiceHandler.SearchITServices)

	mux.HandleFunc("POST /service-offerings/search", serviceOfferingHandler.SearchServiceOfferings)

	mux.HandleFunc("POST /groups/search", groupHandler.SearchGroups)
	if groupDetailHandler != nil {
		mux.HandleFunc("GET /groups/{id}", groupDetailHandler.GetGroup)
	}

	if configurationItemHandler != nil {
		mux.HandleFunc("POST /configuration-items/search", configurationItemHandler.SearchConfigurationItems)
	}

	// CreateComment/SearchComments stay open to any validated caller --
	// customer-portal-backend calls both so customers can post and read
	// comments on their own cases (SearchComments' own row-level security,
	// migrations 0147/0175/0191, is what scopes a customer to comments they
	// may see). GetComment/UpdateComment/DeleteComment/GetCommentEditHistory
	// are internalOnly: unlike create/search, no customer-facing caller uses
	// any of the four (confirmed: customer-portal-backend's own entity
	// client only ever calls CreateComment/SearchComments), and -- now that
	// none of the four performs its own author/role check any more, that
	// decision having moved entirely to csm-portal-backend (see
	// comment_service.go's own doc comments) -- leaving them open would let
	// any caller with a merely-valid token edit, delete, or read any
	// comment/its history directly, bypassing csm-portal-backend's checks
	// entirely. This does not reintroduce any per-comment author/role check
	// here; it only restricts WHO may reach these four routes at all, back to
	// the same "internal caller" boundary nearly every other mutating route
	// in this file already uses.
	mux.HandleFunc("POST /comments", commentHandler.CreateComment)
	mux.HandleFunc("POST /comments/search", commentHandler.SearchComments)
	mux.HandleFunc("GET /comments/{id}", internalOnly(accessSvc, commentHandler.GetComment))
	mux.HandleFunc("PATCH /comments/{id}", internalOnly(accessSvc, commentHandler.UpdateComment))
	mux.HandleFunc("DELETE /comments/{id}", internalOnly(accessSvc, commentHandler.DeleteComment))
	mux.HandleFunc("GET /comments/{id}/history", internalOnly(accessSvc, commentHandler.GetCommentEditHistory))

	mux.HandleFunc("GET /slas/{id}", internalOnly(accessSvc, taskSlaHandler.GetTaskSla))
	mux.HandleFunc("POST /slas/search", internalOnly(accessSvc, taskSlaHandler.SearchTaskSlas))
	mux.HandleFunc("GET /projects/{id}/slas/report", internalOnly(accessSvc, slaReportHandler.GetProjectSlaReport))

	// Registered unconditionally; the non-ServiceNow data source is served by
	// service.NewUnavailableTaskService, which answers 503 (see above).
	mux.HandleFunc("POST /cases/{id}/tasks/search", guardCaseID(taskHandler.SearchCaseTasks))
	mux.HandleFunc("POST /tasks/search", taskHandler.SearchTasks)
	mux.HandleFunc("GET /tasks/{id}", taskHandler.GetTask)
	mux.HandleFunc("POST /cases/{id}/tasks", guardCaseID(taskHandler.CreateCaseTask))
	mux.HandleFunc("PATCH /tasks/{id}", taskHandler.UpdateTask)

	mux.HandleFunc("GET /incidents/{id}", internalOnly(accessSvc, incidentHandler.GetIncident))
	mux.HandleFunc("PATCH /incidents/{id}", internalOnly(accessSvc, incidentHandler.PatchIncident))
	mux.HandleFunc("POST /incidents", internalOnly(accessSvc, incidentHandler.CreateIncident))
	mux.HandleFunc("GET /incidents/create-defaults", internalOnly(accessSvc, incidentHandler.GetIncidentCreateDefaults))
	mux.HandleFunc("POST /incidents/search", internalOnly(accessSvc, incidentHandler.SearchIncidents))
	mux.HandleFunc("POST /incidents/aggregate", internalOnly(accessSvc, incidentHandler.AggregateIncidents))
	mux.HandleFunc("POST /incidents/{id}/activities/search", internalOnly(accessSvc, incidentHandler.SearchIncidentActivities))
	mux.HandleFunc("POST /incidents/{id}/specialist-handoffs", internalOnly(accessSvc, incidentHandler.HandOffIncidentToSpecialist))
	mux.HandleFunc("POST /incidents/autoclose", internalOnly(accessSvc, incidentAutocloseHandler.Autoclose))
	mux.HandleFunc("GET /specialist-handoff-teams", internalOnly(accessSvc, incidentHandler.ListSpecialistHandoffTeams))

	// SRE alerts the alert consumer stored (Operations > Alerts, migrations 0306 and 0308): Postgres
	// only, read-only, and internal only twice over: internalOnly on the route and alert's own RLS.
	// /sre-alerts, because /alerts/{id} is ServiceNow's incident alert.
	if db != nil {
		sreAlertHandler := handler.NewSreAlertHandler(service.NewSreAlertService(repository.NewSreAlertRepository(repository.NewScoped(db)),
			service.WithDeploymentPanel(cfg.AlertSmartGroupWindow, cfg.IncidentDefaultServiceID)))
		mux.HandleFunc("POST /sre-alerts/search", internalOnly(accessSvc, sreAlertHandler.SearchSreAlerts))
		mux.HandleFunc("GET /sre-alerts/facets", internalOnly(accessSvc, sreAlertHandler.GetSreAlertFacets))
		mux.HandleFunc("GET /sre-alerts/{id}", internalOnly(accessSvc, sreAlertHandler.GetSreAlert))
		mux.HandleFunc("GET /incidents/{id}/deployment-alerts", internalOnly(accessSvc, sreAlertHandler.GetIncidentDeploymentAlerts))
		// Smart incidents (migration 0323): read only, under the caller's identity, so their RLS applies too.
		smartIncidentHandler := handler.NewSmartIncidentHandler(service.NewSmartIncidentReadService(
			repository.NewSmartIncidentReader(repository.NewScoped(db))))
		mux.HandleFunc("GET /incidents/{id}/smart-incident", internalOnly(accessSvc, smartIncidentHandler.GetIncidentSmartIncident))
	}

	// Postgres-backed, and deliberately separate from outageHandler above:
	// that one is the ServiceNow-backed outage entity API, this is only the
	// internal-stakeholder notification sweep. They will converge when the
	// outage entity itself moves to Postgres.
	if outageNotificationHandler != nil {
		mux.HandleFunc("POST /outage-notifications/sweep", outageNotificationHandler.SweepOutageNotifications)
		mux.HandleFunc("GET /outages/{id}/notification-state", outageNotificationHandler.GetOutageNotificationState)
	}

	// The SECOND outage notifier, and a different flow from the one above.
	// That is the internal-STAKEHOLDER notice; this is the SRE-facing
	// declaration/resolution pair (ServiceNow's `Outage Communication`).
	// They share the outage table and nothing else -- different audience,
	// different content, different idempotency mechanism.
	//
	// Keyed on the outage NUMBER rather than its id, because the
	// communication log has never carried anything else: ServiceNow's own
	// table has a reference column that is empty on all 336 rows.
	if outageCommunicationHandler != nil {
		mux.HandleFunc("POST /outage-communications/sweep", outageCommunicationHandler.SweepOutageCommunications)
		mux.HandleFunc("GET /outages/{number}/communication-log", outageCommunicationHandler.GetOutageCommunicationLog)
	}

	if outageHandler != nil {
		mux.HandleFunc("POST /outages", outageHandler.CreateOutage)
		mux.HandleFunc("POST /outages/search", outageHandler.SearchOutages)
		mux.HandleFunc("GET /outages/metadata", outageHandler.GetOutageMetadata)
		mux.HandleFunc("GET /outages/{id}", outageHandler.GetOutage)
		mux.HandleFunc("PATCH /outages/{id}", outageHandler.PatchOutage)
		mux.HandleFunc("POST /outages/{id}/communications", outageHandler.AddOutageCommunication)
		mux.HandleFunc("POST /outages/{id}/communications/search", outageHandler.SearchOutageCommunications)
	}

	// Cloud status webhooks: service-to-service, called by csm-scheduled-tasks.
	if cloudStatusDashboardHandler != nil {
		mux.HandleFunc("GET /cloud-status/monitors", cloudStatusDashboardHandler.Monitors)
		mux.HandleFunc("GET /cloud-status/incidents", cloudStatusDashboardHandler.Incidents)
		mux.HandleFunc("GET /cloud-status/availabilities", cloudStatusDashboardHandler.Availabilities)
		mux.HandleFunc("GET /cloud-status/availability-history", cloudStatusDashboardHandler.AvailabilityHistory)
		mux.HandleFunc("GET /cloud-status/incidents/{id}", cloudStatusDashboardHandler.IncidentDetail)
	}
	if availabilityHandler != nil {
		// Internal, and it WRITES: every other /cloud-status route is a read
		// the dashboard makes, this one recomputes and replaces rows.
		// internalOnly: auth.Middleware only validates a token, so without
		// this a customer's user token could trigger the recompute.
		mux.HandleFunc("POST /internal/availability/sweep", internalOnly(accessSvc, availabilityHandler.Sweep))
	}
	if cloudStatusHandler != nil {
		mux.HandleFunc("POST /internal/cloud-status/sweep", cloudStatusHandler.Sweep)
		mux.HandleFunc("GET /internal/cloud-status/pending", cloudStatusHandler.Pending)
		mux.HandleFunc("POST /internal/cloud-status/{id}/delivery", cloudStatusHandler.RecordDelivery)
		mux.HandleFunc("POST /internal/cloud-status/{id}/claim", cloudStatusHandler.Claim)
	}

	mux.HandleFunc("POST /problems", internalOnly(accessSvc, problemHandler.CreateProblem))
	mux.HandleFunc("POST /problems/search", internalOnly(accessSvc, problemHandler.SearchProblems))
	mux.HandleFunc("POST /problems/aggregate", internalOnly(accessSvc, problemHandler.AggregateProblems))
	mux.HandleFunc("GET /problems/{id}", internalOnly(accessSvc, problemHandler.GetProblem))
	mux.HandleFunc("PATCH /problems/{id}", internalOnly(accessSvc, problemHandler.PatchProblem))

	mux.HandleFunc("POST /incident-tasks/search", internalOnly(accessSvc, incidentTaskHandler.SearchIncidentTasks))
	mux.HandleFunc("POST /incident-tasks/aggregate", internalOnly(accessSvc, incidentTaskHandler.AggregateIncidentTasks))
	mux.HandleFunc("GET /incident-tasks/{id}", internalOnly(accessSvc, incidentTaskHandler.GetIncidentTask))
	mux.HandleFunc("PATCH /incident-tasks/{id}", internalOnly(accessSvc, incidentTaskHandler.PatchIncidentTask))

	if alertHandler != nil {
		mux.HandleFunc("GET /alerts/{id}", alertHandler.GetAlert)
	}

	if smartAlertHandler != nil {
		mux.HandleFunc("GET /smart-alerts/{id}", smartAlertHandler.GetSmartAlert)
	}

	mux.HandleFunc("POST /conversations/search", conversationHandler.SearchConversations)
	mux.HandleFunc("GET /conversations/{id}", conversationHandler.GetConversation)
	mux.HandleFunc("POST /conversations", conversationHandler.CreateConversation)
	mux.HandleFunc("PATCH /conversations/{id}", conversationHandler.UpdateConversation)

	mux.HandleFunc("GET /metadata", globalHandler.GetSystemMetadata)
	mux.HandleFunc("POST /search", globalHandler.GlobalSearch)

	mux.HandleFunc("POST /escalations/search", escalationHandler.SearchEscalations)
	mux.HandleFunc("POST /escalations", escalationHandler.CreateEscalation)

	mux.HandleFunc("POST /instances/search", instanceHandler.SearchInstances)
	mux.HandleFunc("POST /instances/metrics/search", instanceHandler.SearchInstanceMetrics)
	mux.HandleFunc("POST /instances/usages/search", instanceHandler.SearchInstanceUsage)
	mux.HandleFunc("POST /instances/metrics/stats/search", instanceHandler.SearchInstanceMetricsStats)
	mux.HandleFunc("POST /instances/usages/stats/search", instanceHandler.SearchInstanceUsageStats)
	// Telemetry ingestion for product-consumption-tracking, internal callers
	// only: the writes run as the caller with no project scoping of their own,
	// and the secret key is the credential telemetry signatures are verified
	// with. product-consumption-tracking's client id must be in M2M_CLIENT_IDS.
	if instanceIngestionHandler != nil {
		mux.HandleFunc("POST /instances/meta", internalOnly(accessSvc, instanceIngestionHandler.UpsertInstanceMeta))
		mux.HandleFunc("POST /instances/info", internalOnly(accessSvc, instanceIngestionHandler.InsertInstanceInfo))
		mux.HandleFunc("POST /instances/usage-stats", internalOnly(accessSvc, instanceIngestionHandler.InsertUsageStats))
		mux.HandleFunc("POST /instances/daily-usages/batch", internalOnly(accessSvc, instanceIngestionHandler.ImportDailyUsagesBatch))
		mux.HandleFunc("POST /instances/usage-rollups/daily", internalOnly(accessSvc, instanceIngestionHandler.RollupDailyUsage))
		mux.HandleFunc("POST /instances/usage-rollups/monthly", internalOnly(accessSvc, instanceIngestionHandler.RollupMonthlyUsage))
		mux.HandleFunc("GET /instances/unresolved-products", internalOnly(accessSvc, instanceIngestionHandler.ListUnresolvedProducts))
		mux.HandleFunc("GET /instances/daily-usages/imports", internalOnly(accessSvc, instanceIngestionHandler.ListUsageReportImports))
		mux.HandleFunc("GET /projects/{key}/secret-key", internalOnly(accessSvc, instanceIngestionHandler.GetProjectSecretKey))
		mux.HandleFunc("GET /deployments/by-number/{number}/consumption-secret", internalOnly(accessSvc, instanceIngestionHandler.GetDeploymentConsumptionSecret))
	}

	// Token validation always runs -- there is no config flag to disable it.
	// The JWKS must load right here at startup: a wrong URL panics now instead
	// of silently rejecting every token later (same fail-fast posture as
	// apps/csm-portal/backend).
	tokenValidator, err := auth.NewValidator(context.Background(), auth.Config{
		Issuer:             cfg.AuthIssuer,
		JWKSURL:            cfg.AuthJWKSURL,
		UserTokenAudiences: cfg.AuthUserTokenAudiences,
		ClockSkew:          cfg.AuthClockSkew,
	})
	if err != nil {
		panic("auth: could not initialise token validation: " + err.Error())
	}

	// Both producers are closed together: they are constructed under the
	// same conditions and neither caller has any reason to outlive the
	// other. The Salesforce ingest retry worker stops first, and is waited
	// for, so a re-run in flight is not handed a publisher that has already
	// gone away. Cancelling its context also cancels the re-run's own
	// context (retryOne derives from it), so the wait is short.
	closePublishers := func() {
		// First: an alert in flight may still be creating an incident, which publishes through the producers below.
		stopAlertPipeline()
		// Then: a follow-up in flight may still publish an event or write a tag, so it
		// finishes (bounded) before the workers and producers below go.
		if drainProductDiscussionFollowUps != nil {
			drainCtx, cancel := context.WithTimeout(context.Background(), productDiscussionFollowUpDrainTimeout)
			if err := drainProductDiscussionFollowUps(drainCtx); err != nil {
				slog.Warn("product discussion: follow-ups still running at shutdown; left to the hourly reconciliation", "err", err)
			}
			cancel()
		}
		stopIngestRetry()
		ingestRetryWG.Wait()
		// The deferred-write consumers first: a write in flight finishes
		// (or is left uncommitted for redelivery) before its publishers go.
		if stopSalesforceWriteConsumers != nil {
			stopSalesforceWriteConsumers()
		}
		if salesforceWritePublisher != nil {
			salesforceWritePublisher.Close()
		}
		if eventPublisher != nil {
			eventPublisher.Close()
		}
		if projectEventPublisher != nil {
			projectEventPublisher.Close()
		}
		if incidentEventPublisher != nil && incidentEventPublisher != eventPublisher {
			incidentEventPublisher.Close()
		}
		if srEventPublisher != nil {
			srEventPublisher.Close()
		}
		// Last: the retry worker above can still be invalidating users
		// until it has stopped.
		closeRedis()
	}

	// The audit log's upkeep (migration 0295), called by csm-scheduled-tasks, weekly by default.
	// Off unless CSM_AUDIT_LOG_ENABLED=true: it needs the migration applied and
	// EXECUTE on the audit_* functions for the application's database role.
	if db != nil && cfg.AuditLogEnabled {
		auditLogMaintenanceHandler := handler.NewAuditLogMaintenanceHandler(
			service.NewAuditLogMaintenanceService(repository.NewAuditLogRepository(repository.NewScoped(db)), cfg.AuditLogMonthsAhead, cfg.AuditLogRetentionMonths))
		mux.HandleFunc("POST /audit-log/maintenance", serviceOnly(accessSvc, auditLogMaintenanceHandler.Run))

		// The CSM portal's audit log screen (migrations 0318, 0320): read the log, and ask
		// for changes to which tables are audited. The service accepts only csm-portal-backend acting for a
		// signed-in internal person, after its own admin check.
		auditLogAdminHandler := handler.NewAuditLogAdminHandler(service.NewAuditLogAdminService(
			repository.NewAuditLogAdminRepository(repository.NewScoped(db)),
			repository.NewCaseEscalationAccessRepository(db), accessSvc, cfg.CSMPortalBackendClientID))
		mux.HandleFunc("POST /audit-log/search", auditLogAdminHandler.Search)
		mux.HandleFunc("GET /audit-log/tables", auditLogAdminHandler.ListTables)
		mux.HandleFunc("GET /audit-log/tables/{table}/columns", auditLogAdminHandler.ListColumns)
		// What is audited changes only through a request that a second admin approves.
		mux.HandleFunc("POST /audit-log/requests", auditLogAdminHandler.CreateRequest)
		mux.HandleFunc("GET /audit-log/requests", auditLogAdminHandler.ListRequests)
		mux.HandleFunc("POST /audit-log/requests/{id}/approve", auditLogAdminHandler.Approve)
		mux.HandleFunc("POST /audit-log/requests/{id}/reject", auditLogAdminHandler.Reject)
		mux.HandleFunc("POST /audit-log/requests/{id}/cancel", auditLogAdminHandler.Cancel)
	}

	// PLG Customer Success Portal. Every repository, service, handler and route
	// it needs is in plg_routes.go — this is the only part of entity-service's
	// own wiring the merge touches.
	//
	// Gated on db != nil like every other Postgres-backed route above:
	// NewPoolIfNeeded returns a nil pool for DATA_SOURCE=servicenow, and PLG is
	// Postgres-only by construction — its tables do not exist in that mode.
	// Registering anyway would start cleanly and then nil-pointer on the first
	// query of every PLG request. Not registering means those paths 404, which
	// is the truthful answer where PLG has no data to serve.
	if db != nil {
		registerPLGRoutes(mux, db, accessSvc)
	}

	return middleware.CorrelationID(
		middleware.Recovery(
			middleware.Logger(
				middleware.UserIDToken(
					auth.Middleware(tokenValidator)(
						// Timeout wraps the identity lookup too: for an external caller
						// with no cached identity, ResolveScope runs two database
						// queries on the request context, and they must share the
						// same deadline as the handler instead of running unbounded.
						middleware.Timeout(cfg.RequestTimeout)(
							callerIdentityMiddleware(accessSvc)(mux),
						),
					),
				),
			),
		),
	), closePublishers
}

// CRVisibilityFromConfig builds the change request customer-visibility policy
// from CR_STRICT_VISIBILITY_FROM (see config.Config.CRStrictVisibilityFromRaw).
//
// Unset means no cutover: every change request is legacy, which is what
// customers saw before the strict rule existed (the safe default and the
// rollback). An unparsable value is refused at startup by Config.Validate;
// should this ever be reached with one (a caller that skipped Validate) it fails
// CLOSED: strict for every change request, so a typo can never widen what a
// customer sees.
func CRVisibilityFromConfig(cfg *config.Config) repository.CRVisibility {
	from, err := cfg.CRStrictVisibilityFrom()
	if err != nil {
		// Strict for every change request that can exist: a change request is
		// strict when it was created AT OR AFTER the instant, so the instant is
		// the earliest one a row could carry, never a far-future one (which would
		// make every row legacy, the opposite of failing closed).
		epoch := time.Unix(0, 0).UTC()
		return repository.CRVisibility{StrictFrom: &epoch}
	}
	return repository.CRVisibility{StrictFrom: from}
}

// logCRVisibility says at startup which visibility mode this process runs in:
// unset is also the state in which a deployment that means to be strict is
// silently NOT strict, so it is a WARN, not a note.
func logCRVisibility(cfg *config.Config) {
	from, err := cfg.CRStrictVisibilityFrom()
	switch {
	case err != nil:
		log.Printf("ERROR: %v -- treating EVERY change request as strict (visible to a customer only when designated to them)", err)
	case from == nil:
		log.Printf("WARN: CR_STRICT_VISIBILITY_FROM is not set: every change request is treated as legacy, so a customer sees every change request of their project past Authorize (and, in addition, the ones designated to them); set it to this release's instant to turn the designated-only rule on for change requests created from then on")
	default:
		log.Printf("change request customer visibility: strict (designated-only) for change requests created at or after %s; earlier ones are legacy", from.Format(time.RFC3339))
	}
}
