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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/holidays"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/scim"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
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
		// Nothing reads the policy without a database (tests may pass a nil pool),
		// so only say which mode this process is in when it matters.
		logCRVisibility(cfg)
	}
	// accessSvc resolves the caller's AccessScope from the validated identity
	// auth.Middleware attaches to every request (see AccessService's own doc
	// comment for the full decision table). Constructed once and shared by
	// every service that scopes its reads by it.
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
	userSvc := service.NewUserService(userRepo, accessSvc, cfg.CSMPortalBackendClientID)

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
	// REDIS_URL or REDIS_ADDR is set (see internal/cache).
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
	// alert_incident_mapping are Postgres-backed and registered only when a
	// pool is available (main always passes one; tests may not). Gate the
	// whole chain on db != nil: nil handler means the routes below are never
	// registered, and nil service means EventPublisherService records nothing
	// rather than dereferencing a nil pool.
	var eventPublishFailureSvc service.EventPublishFailureService
	var eventPublishFailureHandler *handler.EventPublishFailureHandler
	if db != nil {
		eventPublishFailureSvc = service.NewEventPublishFailureService(repository.NewEventPublishFailureRepository(db))
		eventPublishFailureHandler = handler.NewEventPublishFailureHandler(eventPublishFailureSvc)
	}

	// EventPublisherService is optional, gated on EventHubBroker (see
	// config.Config.EventHubBroker's doc comment). Also gated on
	// EventPublishingEnabled, a separate safe-by-default kill switch: Event
	// Hub can be fully configured and this still stays nil until that's
	// explicitly turned on. nil when unset; every caller already handles that. eventPublishFailureSvc is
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
	var smeGitIssueAlertHandler *handler.SMEGitIssueAlertHandler
	var smeGitIssueStatusHandler *handler.SMEGitIssueStatusHandler
	var caseGitIssueRecordHandler *handler.CaseGitIssueRecordHandler
	var caseAlertSettingsHandler *handler.CaseAlertSettingsHandler
	var abtAlertRuleHandler *handler.ABTAlertRuleHandler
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
	var approvalRequestHandler *handler.ApprovalRequestHandler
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
	accountHandler := handler.NewAccountHandler(service.WithAIToolUsageAdmin(service.NewAccountService(accountRepo, accessSvc), cfg.CSMPortalBackendClientID))

	// teamHandler: see TeamService's own doc comment for why this is a new
	// capability, not a migrated one. Gated on db != nil like every other
	// Postgres-only handler above.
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

	// acpReopenCheckHandler serves the daily ACP reopen check; set when the
	// reopen check is on.
	var acpReopenCheckHandler *handler.ACPReopenCheckHandler
	if db != nil && cfg.SalesEntityConfigured() {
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
			return service.WithProjectIngest(svc, service.ProjectIngest{
				Projects:      projectIngestRepo,
				SalesEntity:   salesEntityClient,
				InsertEnabled: cfg.CSMMigrationSalesforceProjectInsertEnabled,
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
				"publishes", projectEventPublisher != nil)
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
		log.Printf("CSM_ACP_REOPEN_ENABLED is set but the ACP reopen check needs a database and the SALES_ENTITY_* client; it stays off")
	}

	// POST /users/me/memberships/register (H-0 of the customer onboarding flow).
	// Postgres-only, and on unless CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED is
	// "false": with the flag off the route is not registered at all, so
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
			projectEventPublisher,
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
		// This service is the only one that talks to Azure Blob Storage: the portal
		// backends and the notification service send and read files through it.
		attachmentStore := newAttachmentFileStore(cfg)
		directTransfers := directTransferOptions(cfg, attachmentStore)
		limits := service.StoredAttachmentLimits{
			MaxBytes:            cfg.AttachmentMaxBytes,
			InlineTotalMaxBytes: cfg.InlineImagesTotalMaxBytes,
			DirectTransfers:     len(directTransfers) > 0,
			DirectMinBytes:      cfg.AttachmentDirectMinBytes,
			DirectMaxBytes:      cfg.AttachmentDirectMaxBytes,
		}
		storedAttachmentSvc = service.NewStoredAttachmentService(storedAttachmentRepo, limits)
		// A portal admin may delete an attachment they did not upload, asked
		// for by the CSM portal backend alone.
		storedAttachmentSvc = service.WithStoredAttachmentAdminDelete(storedAttachmentSvc, cfg.CSMPortalBackendClientID)
		// Comments created or edited from here on attach the images they show.
		inlineImageLinker, _ = storedAttachmentSvc.(service.InlineImageLinker)
		attachmentFiles := service.NewStoredAttachmentFileService(storedAttachmentSvc, attachmentStore, cfg.AttachmentMaxConcurrentTransfers,
			directTransfers...)
		// With the file store the cleanup removes unlinked files itself.
		uploadCleanup := service.WithFileStore(service.NewAttachmentUploadCleanupService(storedAttachmentRepo, accessSvc), attachmentStore)
		storedAttachmentHandler = handler.NewStoredAttachmentHandler(storedAttachmentSvc).
			WithFiles(attachmentFiles).
			WithUploadCleanup(uploadCleanup).
			WithRetention(service.NewAttachmentRetentionService(storedAttachmentRepo, accessSvc, attachmentStore))
	}

	// The portal-driven membership writes. Gated on a pool AND
	// cfg.HasPortalMembershipWrites() -- the flag and a complete
	// sales-entity-service connection -- because every one of
	// these writes is half a Postgres transaction and half a Salesforce
	// call. When the flag is "false" or the connection is incomplete, a nil
	// handler means the routes below are
	// never registered, so a portal built against them fails loudly with a
	// 404 rather than writing one system and not the other.
	var projectMembershipHandler *handler.ProjectMembershipHandler
	// internalMemberHandler serves the internal-project member routes. It needs
	// only the database, so it is not behind the Salesforce-backed flag below.
	var internalMemberHandler *handler.InternalMemberHandler
	if db != nil {
		internalMemberHandler = handler.NewInternalMemberHandler(service.NewInternalMemberService(service.MembershipWriteDeps{
			Publisher:       projectEventPublisher,
			Failures:        eventPublishFailureSvc,
			Access:          accessSvc,
			Admins:          repository.NewAccountAdminRepository(db),
			UserCache:       userCacheInvalidator,
			InternalMembers: repository.NewInternalMembershipRepository(repository.NewScoped(db)),
		}))
	}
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

			InternalMembers: repository.NewInternalMembershipRepository(repository.NewScoped(db)),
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

	// Allocation-app events into customer engagements; on unless the flag is "false".
	var customerEngagementAllocationHandler *handler.CustomerEngagementAllocationHandler
	if db != nil && cfg.HasCustomerEngagementIngest() {
		customerEngagementAllocationHandler = handler.NewCustomerEngagementAllocationHandler(
			service.NewCustomerEngagementAllocationService(
				repository.NewCustomerEngagementAllocationRepository(repository.NewScoped(db)),
				cfg.CustomerEngagementFirefightingTypeID),
			cfg.M2MClientIDs)
	}

	accountContactRepo := repository.NewAccountContactRepository(db)
	accountContactHandler := handler.NewAccountContactHandler(service.NewAccountContactService(accountContactRepo, accessSvc))

	// The Salesforce-ingested sf_* tables.
	sfReadRepo := repository.NewSalesforceReadRepository(db)
	opportunityHandler := handler.NewOpportunityHandler(service.NewOpportunityService(sfReadRepo, accessSvc))
	invoiceHandler := handler.NewInvoiceHandler(service.NewInvoiceService(sfReadRepo, accessSvc))
	projectOpportunityLinkHandler := handler.NewProjectOpportunityLinkHandler(service.NewProjectOpportunityLinkService(sfReadRepo, accessSvc))

	projectRepo := repository.NewProjectRepository(repository.NewScoped(db))
	activeProjectSvc := service.NewProjectService(projectRepo, accessSvc)
	projectHandler := handler.NewProjectHandler(activeProjectSvc)
	projectConsumptionHandler := handler.NewProjectConsumptionHandler(activeProjectSvc)

	projectContactRepo := repository.NewProjectContactRepository(db)
	activeProjectContactSvc := service.WithProjectContactSalesforceSync(
		service.NewProjectContactService(projectContactRepo, accessSvc), salesforceWriteRequestRepo)
	projectContactHandler := handler.NewProjectContactHandler(activeProjectContactSvc)

	// activeProjectUpdateSvc backs PATCH /projects/{id} -- see
	// pgProjectUpdateService's own doc comment for exactly which fields it
	// accepts (unsupported fields are rejected with a ValidationError, not
	// silently dropped).
	activeProjectUpdateSvc := service.NewProjectUpdateService(projectRepo, userRepo, accessSvc)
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

	// The narrower metadata and case-stats services are built first and
	// composed into the full ProjectStatsService, which delegates those two
	// methods to them rather than reimplementing either.
	//
	// ProjectMetadataService and ProjectCaseStatsService remain separate
	// interfaces, and keep their own handlers, because each was portable to
	// Postgres before the rest of the bundle was.
	projectMetadataSvc := service.NewProjectMetadataService(referenceDataRepo)
	// accessSvc is passed in so a by-id stats read is scoped to what the caller
	// may see. Unlike the scoped list endpoints, which fold the scope into
	// their WHERE clause, the project id here comes from the path and needs an
	// explicit check.
	projectCaseStatsSvc := service.NewProjectCaseStatsService(
		repository.NewProjectCaseStatsRepository(repository.NewScoped(db)), referenceDataRepo, accessSvc)
	projectStatsSvc := service.NewProjectStatsService(
		repository.NewProjectStatsRepository(repository.NewScoped(db), crVisibility), referenceDataRepo, accessSvc,
		projectMetadataSvc, projectCaseStatsSvc)
	projectMetadataHandler := handler.NewProjectMetadataHandler(projectMetadataSvc)
	projectCaseStatsHandler := handler.NewProjectCaseStatsHandler(projectCaseStatsSvc)
	projectStatsHandler := handler.NewProjectStatsHandler(projectStatsSvc)

	productRepo := repository.NewProductRepository(db)
	productSvc := service.NewProductService(productRepo)
	productHandler := handler.NewProductHandler(productSvc)

	productVersionRepo := repository.NewProductVersionRepository(db)
	productVersionSvc := service.NewProductVersionService(productVersionRepo)
	productVersionHandler := handler.NewProductVersionHandler(productVersionSvc)

	deploymentRepo := repository.NewDeploymentRepository(repository.NewScoped(db))
	activeDeploymentSvc := service.NewDeploymentService(deploymentRepo)
	deploymentHandler := handler.NewDeploymentHandler(activeDeploymentSvc)

	// KB features are Postgres-only, like event_publish_failures above --
	// a nil pool panics on first query rather than at construction. Gate the
	// whole chain on it: nil handlers mean the KB routes below are never
	// registered when there's no database to serve them.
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
	activeDeployedProductSvc := service.NewDeployedProductService(deployedProductRepo, accessSvc)
	deployedProductHandler := handler.NewDeployedProductHandler(activeDeployedProductSvc)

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
	// slaEngineSvc below (NewCaseService via WithSLAEngine) already tolerates a nil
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
	activeCaseSvc := service.NewCaseService(caseRepo, userRepo, eventPublisher, accessSvc, projectContactRepo)
	activeCaseSvc = service.WithDeletedAttachmentsForCSMPortal(activeCaseSvc, cfg.CSMPortalBackendClientID)
	activeCaseSvc = service.WithInlineImageLinker(activeCaseSvc, inlineImageLinker)
	// CreateCase rejects a case/SR whose deployed product's category doesn't
	// satisfy its project type's own Default Case/SR Creation Product Category
	// allow-list -- see caseService.validateDeployedProductCategoryForType's
	// own doc comment.
	activeCaseSvc = service.WithProductCategoryEnforcement(activeCaseSvc, referenceDataRepo, deployedProductRepo)
	// The severity a new service request gets when none is sent.
	activeCaseSvc = service.WithServiceRequestDefaultSeverity(activeCaseSvc, cfg.ServiceRequestDefaultSeverity)
	// POST /cases/volume-trend's per-day cache -- Redis-backed or in-memory,
	// see volumeTrendCache's own construction above.
	activeCaseSvc = service.WithCaseVolumeTrendCache(activeCaseSvc, volumeTrendCache)
	// PATCH /cases/{id} with a "type" (the CSM portal's "Change case type")
	// moves the case between extension tables in one Postgres transaction --
	// see caseService.transferCaseType.
	activeCaseSvc = service.WithCaseTypeTransfer(activeCaseSvc, caseRepo)
	// Without this, isSupportEngineerAuthor always returns false -- the SLA
	// response-clock completion signal and
	// events.CommentAddedPayload.IsSupportEngineerResponse never fire.
	activeCaseSvc = service.WithCSEngineerRole(activeCaseSvc, cfg.CSEngineerRole)
	// Without this, s.slaEngine is always nil, so CreateCase never registers
	// SLA clocks and UpdateCase never revises them on a severity change.
	// slaEngineSvc is nil when CSM_SLA_ENGINE_ENABLED=false or no database is
	// configured, which WithSLAEngine (and every slaEngine call site) tolerates.
	activeCaseSvc = service.WithSLAEngine(activeCaseSvc, slaEngineSvc)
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
		approvalRequestRepo := repository.NewApprovalRequestRepository(db)
		announcementRequestHandler = handler.NewAnnouncementRequestHandler(
			service.WithAnnouncementApprovals(
				service.NewAnnouncementRequestService(repository.NewAnnouncementRequestRepository(db), activeCaseSvc, accessSvc),
				approvalRequestRepo, eventPublisher),
		)
		// Approval requests for banners and announcements. Who may approve is
		// csm-portal-backend's check; the second-person rule is enforced here.
		approvalRequestHandler = handler.NewApprovalRequestHandler(
			service.NewApprovalRequestService(approvalRequestRepo, accessSvc, cfg.CSMPortalBackendClientID, eventPublisher),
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
		// Portal and rota admins may also add holidays by hand
		// (migration 0293), the only source where no calendar is configured.
		publicHolidaySvc := service.WithHolidayEditorCheck(
			service.WithHolidayTagPlacer(
				service.NewPublicHolidayService(publicHolidayRepo, accessSvc, holidayCalendar, employeeLocations),
				holidayAvailabilitySvc),
			service.HolidayEditorCheck(scheduleSvc))
		publicHolidayHandler = handler.NewPublicHolidayHandler(publicHolidaySvc)
		// First run shortly after start, then daily, always: with no calendar
		// or employee service the run fetches nothing but still places the
		// coming weeks' Public holiday tags for the holidays added by hand.
		// Stopped with the other background workers by closePublishers.
		ingestRetryWG.Add(1)
		go func() {
			defer ingestRetryWG.Done()
			service.RunPublicHolidayRefresh(ingestRetryCtx, publicHolidaySvc, 2*time.Minute, 24*time.Hour)
		}()
		if holidayCalendar != nil || employeeLocations != nil {
			slog.Info("team schedule public holidays: daily refresh enabled",
				"calendar", holidayCalendar != nil, "employeeLocations", employeeLocations != nil)
		} else {
			slog.Warn("team schedule public holidays: HOLIDAY_CALENDAR_* and HR_ENTITY_* unset; holidays come only from the portal (added by hand), and the daily run only places their tags")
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
	// customer_call (migration 0073) backs call requests.
	callRequestRepo := repository.NewCallRequestRepository(repository.NewScoped(db))
	activeCallRequestSvc := service.NewCallRequestService(callRequestRepo, userRepo)
	callRequestHandler := handler.NewCallRequestHandler(activeCallRequestSvc)

	// Set only when the GitHub integration is enabled; otherwise the route is
	// not registered.
	var caseGithubIssueHandler *handler.CaseGithubIssueHandler
	if githubClient != nil {
		// Files the issue against GitHub and writes the issue number onto the
		// case, which is what opens the outbound gate for it.
		caseGithubIssueHandler = handler.NewCaseGithubIssueHandler(
			service.NewCaseGithubIssueService(githubClient, githubSyncRepo, activeCaseSvc, githubLabelSet))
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
	activeEscalationSvc := service.NewEscalationService(escalationRepo, userRepo, caseRepo, accessSvc)
	// case.escalated is what emails an escalation's notification list. On
	// unless CASE_ESCALATION_NOTICES_ENABLED=false. See
	// Config.CaseEscalationNoticesOn.
	if cfg.CaseEscalationNoticesOn() {
		activeEscalationSvc = service.WithEscalationNotices(activeEscalationSvc, eventPublisher)
	}
	escalationHandler := handler.NewEscalationHandler(activeEscalationSvc)
	caseEscalationSvc := service.NewCaseEscalationService(activeEscalationSvc, activeCaseSvc)
	if db != nil {
		// The ABT team leads (who may de-escalate) live in Postgres team data.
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
	activeChangeRequestSvc := service.NewChangeRequestService(changeRequestRepo, userRepo)
	activeChangeRequestSvc = service.WithChangeRequestInlineImageLinker(activeChangeRequestSvc, inlineImageLinker)
	changeRequestHandler := handler.NewChangeRequestHandler(activeChangeRequestSvc)

	timeCardRepo := repository.NewTimeCardRepository(repository.NewScoped(db))
	activeTimeCardSvc := service.NewTimeCardService(timeCardRepo, userRepo)
	if queryHourSvc != nil {
		activeTimeCardSvc = service.WithTimeCardProjectHours(activeTimeCardSvc, queryHourSvc)
	}
	timeCardHandler := handler.NewTimeCardHandler(activeTimeCardSvc)

	// sr_category/catalog_item/catalog_item_category/catalog_variable/
	// sr_category_routing_rule (migrations 000067-000071) back the service
	// request catalog.
	catalogRepo := repository.NewCatalogRepository(repository.NewScoped(db))
	activeCatalogSvc := service.NewCatalogService(catalogRepo, accessSvc)
	catalogHandler := handler.NewCatalogHandler(activeCatalogSvc)
	// After the switch above: a service request raised from the catalog form
	// takes its subject and description from its answers. activeCaseSvc is the
	// same *caseService the case handler already holds, so this reaches it.
	activeCaseSvc = service.WithServiceRequestCatalog(activeCaseSvc, activeCatalogSvc)
	// A service request raised from a catalog item marked csm_only (migration
	// 0311) is refused for anyone but WSO2 staff in the CSM portal.
	activeCaseSvc = service.WithCSMOnlyCatalogItemCheck(activeCaseSvc, catalogRepo)

	// Case auto-closure (reminders and automatic closure of Awaiting Info /
	// Solution Proposed tickets). Needs the Postgres case tables. It acts as the
	// system user named by AUTOCLOSURE_SYSTEM_USER_EMAIL when that is set, and as
	// the system itself ("System user", no user row) when it is not. Driven by
	// operations/csm-scheduled-tasks, which is what switches it on.
	//
	// It acts through activeCaseSvc, so its comments, state changes and the close
	// go through the same path as every other case write.
	autoclosureSvc := service.NewAutoclosureService(
		repository.NewAutoclosureRepository(repository.NewScoped(db)),
		activeCaseSvc, accessSvc, cfg.AutoclosureSystemUserEmail)
	// A case closed for inactivity is queued for the customer's own
	// verification (the Pending Verification feature) where the project
	// has that turned on.
	service.WithPendingVerificationQueue(autoclosureSvc, repository.NewPendingVerificationRepository(repository.NewScoped(db)))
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

	// Case feedback (CSAT submissions) is read from work_item_feedback
	// (migration 0102).
	activeFeedbackSvc := service.NewPostgresFeedbackService(repository.NewFeedbackRepository(repository.NewScoped(db)))
	feedbackHandler := handler.NewFeedbackHandler(activeFeedbackSvc)

	// Product vulnerabilities are served from Postgres, sync included; the
	// options cache (Redis, when configured) drops its entries after a
	// successful sync.
	activeProductVulnerabilitySvc := service.NewProductVulnerabilityService(repository.NewProductVulnerabilityRepository(db))
	if productVulnerabilityOptionsCache != nil {
		activeProductVulnerabilitySvc = service.NewCachedProductVulnerabilityService(activeProductVulnerabilitySvc, productVulnerabilityOptionsCache)
	}
	productVulnerabilityHandler := handler.NewProductVulnerabilityHandler(activeProductVulnerabilitySvc, cfg.M2MClientIDs)

	// incident/problem/incident_task/conversation (migrations 000057-000060,
	// 000066) -- see incident_repo.go/problem_repo.go's own doc comments for
	// what's implemented (reads) vs. still ServiceUnavailableError (writes
	// needing work_item.number generation or undiscoverable business rules).
	incidentRepo := repository.NewIncidentRepository(repository.NewScoped(db), cfg.IncidentExtraAssignmentGroupIDs...)
	// The platform creates incidents itself, so it publishes incident.created
	// (what the call-escalation ladders start from) and takes work notes.
	activeIncidentSvc := service.NewIncidentServiceWithPublisher(incidentRepo, userRepo, incidentEventPublisher)
	// This engine's own in-process SLA clock registration/revision/state
	// effects, now also wired into incidents (previously case-only) -- see
	// SLAEngineService.RegisterIncidentClocks' own doc comment. Same
	// slaEngineSvc instance constructed above for cases (nil when
	// CSM_SLA_ENGINE_ENABLED=false or no database, which
	// WithIncidentSLAEngine tolerates), mirroring
	// activeCaseSvc's identical WithSLAEngine wiring. Only one real
	// sla_policy row currently matches anything for incidents -- see that
	// doc comment for which one and why everything else is a safe no-op for
	// now.
	activeIncidentSvc = service.WithIncidentSLAEngine(activeIncidentSvc, slaEngineSvc)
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
		// SME call alerts for P0 Git issues opened from CRE cases: the product
		// SME teams, their leads and the settings (migration 0311).
		smeGitIssueAlertHandler = handler.NewSMEGitIssueAlertHandler(
			service.NewSMEGitIssueAlertService(repository.NewSMEGitIssueAlertRepository(db),
				repository.NewPagingChainRepository(db), accessSvc, cfg.AuthAdminRoles),
		)
		// The Git issues filed from a case (migration 0312), recorded by the
		// CSM portal backend; each new one is published on the operations
		// topic for csm-notification-service, which calls the SME leads for a
		// P0. srEventPublisher is nil without that topic: recorded, not sent.
		// The event is queued in event_outbox with the record and published
		// at once; one that failed is retried by the drainer, stopped with
		// the ingest retry worker before the producers close.
		gitIssueOutbox := repository.NewCaseGitIssueOpenedOutbox(repository.NewScoped(db))
		gitIssueRecords := repository.NewCaseGitIssueRecordRepository(repository.NewScoped(db))
		caseGitIssueRecordHandler = handler.NewCaseGitIssueRecordHandler(
			service.NewCaseGitIssueRecordService(gitIssueRecords, accessSvc, srEventPublisher, gitIssueOutbox),
		)
		// A P0 issue seen on GitHub calls the SME leads too, filed from a case
		// or not: the trigger sits in front of the issue sync on the GitHub
		// webhook. In front of both, the state recorder keeps what each
		// delivery says about an SME repository's issue (migration 0315), which
		// GET /sme-git-issues/status gives csm-notification-service to stop
		// the calls once the issue is taken or closed. Only the delivery
		// handler gets them; githubSync itself stays unwrapped for the
		// in-place options set on it above.
		gitIssueStates := repository.NewSMEGitIssueStateRepository(repository.NewScoped(db))
		smeGitIssueStatusHandler = handler.NewSMEGitIssueStatusHandler(service.NewSMEGitIssueStatusService(gitIssueStates))
		if githubDeliveryHandler != nil {
			var deliveries service.GithubSyncService = githubSync
			if srEventPublisher != nil {
				deliveries = service.WithSMEGitIssueTrigger(githubSync, gitIssueRecords, srEventPublisher, gitIssueOutbox)
			}
			githubDeliveryHandler = handler.NewGithubDeliveryHandler(
				service.WithSMEGitIssueStateRecorder(deliveries, gitIssueStates), cfg.M2MClientIDs)
		}
		if srEventPublisher != nil {
			drainer := service.NewCaseGitIssueOpenedDrainer(gitIssueOutbox, srEventPublisher, 30*time.Second)
			ingestRetryWG.Add(1)
			go func() {
				defer ingestRetryWG.Done()
				drainer.Run(repository.WithSystemIdentity(ingestRetryCtx))
			}()
		}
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
		// managers and CS leadership.
		deprecatedProductUsageReportHandler = handler.NewDeprecatedProductUsageReportHandler(
			service.NewDeprecatedProductUsageReportService(
				repository.NewDeprecatedProductUsageReportRepository(repository.NewScoped(db))))
		// Long-open cases report: the cases still being worked on after a
		// given age, in two tables by their project's onboarding status. It
		// reads the Postgres case tables.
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
		// catalogue (the change request service is a pointer the handler shares).
		service.WithStandardChangeTemplates(activeChangeRequestSvc, standardChangeRepo)
		portalBannerHandler = handler.NewPortalBannerHandler(
			service.WithBannerApprovals(
				service.NewPortalBannerService(repository.NewPortalBannerRepository(db), accessSvc, cfg.CSMPortalBackendClientID),
				repository.NewApprovalRequestRepository(db)),
		)
		// Product catalogue routes of the products API. Writes are accepted
		// only from csm-portal-backend (CSM_PORTAL_BACKEND_CLIENT_ID), whose
		// catalogue-manager role check is the one check, as for banners.
		productCatalogHandler = handler.NewProductCatalogHandler(
			service.NewProductCatalogService(repository.NewProductCatalogRepository(db),
				repository.NewProductRepository(db), repository.NewProductVersionRepository(db), accessSvc,
				cfg.CSMPortalBackendClientID),
		)
		// Monthly product regression reports: one business unit's regression
		// cases whose fix ETA was shared last month, for the scheduled task
		// that mails one report per unit.
		productRegressionReportHandler = handler.NewProductRegressionReportHandler(
			service.NewProductRegressionReportService(
				repository.NewProductRegressionReportRepository(repository.NewScoped(db)),
				service.ProductRegressionReportConfig{Tag: cfg.ProductRegressionReportTag}))
		// Monthly EOL product usage report: customers running a product
		// version past its EOL date in Primary Production, for the scheduled
		// task that mails it to account managers and CS leadership.
		eolProductUsageReportHandler = handler.NewEolProductUsageReportHandler(
			service.NewEolProductUsageReportService(
				repository.NewEolProductUsageReportRepository(repository.NewScoped(db))))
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
		abtAlertRuleHandler = handler.NewABTAlertRuleHandler(
			service.NewABTAlertRuleService(
				repository.NewABTAlertRuleRepository(db), repository.NewPagingChainRepository(db), accessSvc,
				service.ABTAlertRuleConfig{
					AdminRoles:       cfg.AuthAdminRoles,
					RuntimeClientIDs: cfg.CaseAlertsRuntimeClientIDs,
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
	// The SRE alert pipeline raises incidents through this same incident service, so an alert-born incident is
	// assigned, published and given SLA clocks like one raised through POST /incidents.
	if cfg.AlertConsumerEnabled() && db != nil {
		stopAlertPipeline = startAlertPipeline(cfg, db, activeIncidentSvc)
	} else if cfg.AlertQueuesWithoutPipeline() {
		// Queues set up with the pipeline off look like a running pipeline that decides nothing, so say why at startup.
		slog.Warn("alert pipeline off: alert queues are configured but ALERTING_VERSION leaves the pipeline off, so they are not read; set ALERTING_VERSION to hybrid or v2 to run it",
			"alertingVersion", cfg.AlertingVersion)
	}
	if cfg.IncidentDefaultServiceID != "" && db != nil {
		go service.CheckIncidentDefaultService(context.Background(), activeIncidentSvc, cfg.IncidentDefaultServiceID)
	}
	incidentHandler := handler.NewIncidentHandler(activeIncidentSvc)

	problemRepo := repository.NewProblemRepository(repository.NewScoped(db))
	activeProblemSvc := service.NewProblemService(problemRepo)
	problemHandler := handler.NewProblemHandler(activeProblemSvc)

	// Incident auto-close: closes incidents left RESOLVED for 14 days
	// (POST /incidents/autoclose, driven by operations/csm-scheduled-tasks'
	// incident_autoclose task). Like case auto-closure above, it closes through
	// the deployment's incident service, as the same system user
	// (AUTOCLOSURE_SYSTEM_USER_EMAIL). Always
	// registered; without the Postgres incident tables it answers 503 (the
	// reason is logged), like the case auto-closure routes.
	var incidentAutocloseSvc service.IncidentAutocloseService
	if db == nil {
		incidentAutocloseSvc = service.NewUnavailableIncidentAutocloseService("incident auto-close needs the Postgres incident tables, and no database is configured")
	} else {
		incidentAutocloseSvc = service.NewIncidentAutocloseService(repository.NewIncidentAutocloseRepository(repository.NewScoped(db)),
			activeIncidentSvc, accessSvc, cfg.AutoclosureSystemUserEmail)
	}
	incidentAutocloseHandler := handler.NewIncidentAutocloseHandler(incidentAutocloseSvc)

	incidentTaskRepo := repository.NewIncidentTaskRepository(repository.NewScoped(db))
	activeIncidentTaskSvc := service.NewIncidentTaskService(incidentTaskRepo)
	incidentTaskHandler := handler.NewIncidentTaskHandler(activeIncidentTaskSvc)

	conversationRepo := repository.NewConversationRepository(repository.NewScoped(db))
	activeConversationSvc := service.NewConversationService(conversationRepo)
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

	// The cloud status port's sweep reads the Postgres outage table, so a
	// portal-created outage has to land there to be seen.
	var outageHandler *handler.OutageHandler
	if cfg.HasDatabase() {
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

	// cloudStatusHandler reads the `outage` table directly rather than through
	// the integration service: the sweep is a background decision over every
	// in-scope outage, not a user-facing read.
	// The public status dashboard's reads, consumed by
	// wso2-enterprise/uptime-dashboard via csm-integration-service. They
	// replace five ServiceNow Scripted REST APIs.
	//
	// *** GATED ON db != nil LIKE EVERY OTHER POSTGRES-ONLY HANDLER. *** Without
	// a pool (tests only) these routes stay unregistered and answer 404 instead
	// of panicking on a nil pool.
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
	// GetSystemMetadata reuses referenceDataRepo above; see globalService's own
	// doc comment for how GlobalSearch answers.
	globalHandler := handler.NewGlobalHandler(service.NewGlobalService(
		referenceDataRepo,
		repository.NewGlobalSearchRepository(repository.NewScoped(db), crVisibility),
		accessSvc,
	))

	// instance/usage tracking tables (migration 0054) -- see
	// instance_repo.go's own doc comment for the caveats around resolving an
	// instance's project/deployment/deployed-product references on this data
	// source.
	instanceRepo := repository.NewInstanceRepository(repository.NewScoped(db))
	activeInstanceSvc := service.NewInstanceService(instanceRepo, accessSvc)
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
	activeITServiceSvc := service.NewITServiceService(itServiceRepo)
	itServiceHandler := handler.NewITServiceHandler(activeITServiceSvc)

	serviceOfferingRepo := repository.NewServiceOfferingRepository(db)
	activeServiceOfferingSvc := service.NewServiceOfferingService(serviceOfferingRepo)
	serviceOfferingHandler := handler.NewServiceOfferingHandler(activeServiceOfferingSvc)

	groupRepo := repository.NewGroupRepository(db, cfg.IncidentExtraAssignmentGroupIDs...)
	activeGroupSvc := service.NewGroupService(groupRepo)
	groupHandler := handler.NewGroupHandler(activeGroupSvc)

	// Same gap as the outage handler above, and the outage form depends on
	// it: its configuration-item picker is this search, so a nil handler here
	// makes the create page unusable even once the outage routes exist.
	var configurationItemHandler *handler.ConfigurationItemHandler
	if cfg.HasDatabase() {
		configurationItemHandler = handler.NewConfigurationItemHandler(service.NewConfigurationItemService(db))
	}

	commentRepo := repository.NewCommentRepository(repository.NewScoped(db), crVisibility)
	activeCommentSvc := service.NewCommentService(commentRepo, userRepo)
	activeCommentSvc = service.WithCommentInlineImageLinker(activeCommentSvc, inlineImageLinker)
	commentHandler := handler.NewCommentHandler(activeCommentSvc)

	taskSlaRepo := repository.NewTaskSlaRepository(repository.NewScoped(db))
	activeTaskSlaSvc := service.NewTaskSlaService(taskSlaRepo)
	taskSlaHandler := handler.NewTaskSlaHandler(activeTaskSlaSvc)

	slaReportHandler := handler.NewSlaReportHandler(service.NewSlaReportService(repository.NewSlaReportRepository(repository.NewScoped(db))))

	// Tasks have no Postgres store. The routes stay registered: with no handler
	// the mux answers 404, while the OpenAPI spec documents a 503 ErrorResponse
	// for these paths, which this stand-in supplies.
	activeTaskSvc := service.NewUnavailableTaskService()
	taskHandler := handler.NewTaskHandler(activeTaskSvc)

	mux := http.NewServeMux()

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

	// Everything the routes need is built by now. The routes themselves are
	// registered per family, in routes_*.go.
	d := routeDeps{
		db:                                  db,
		cfg:                                 cfg,
		accessSvc:                           accessSvc,
		userHandler:                         userHandler,
		savedFilterViewHandler:              savedFilterViewHandler,
		customDashboardHandler:              customDashboardHandler,
		customDashboardShareHandler:         customDashboardShareHandler,
		customDashboardTeamShareHandler:     customDashboardTeamShareHandler,
		customDashboardLinkHandler:          customDashboardLinkHandler,
		eventPublishFailureHandler:          eventPublishFailureHandler,
		eventPublisher:                      eventPublisher,
		slaStatusHandler:                    slaStatusHandler,
		githubDeliveryHandler:               githubDeliveryHandler,
		githubServiceRequestHandler:         githubServiceRequestHandler,
		scheduledTaskRunHandler:             scheduledTaskRunHandler,
		worklogReportHandler:                worklogReportHandler,
		queryHourHandler:                    queryHourHandler,
		alertIncidentMappingHandler:         alertIncidentMappingHandler,
		pendingVerificationHandler:          pendingVerificationHandler,
		announcementRequestHandler:          announcementRequestHandler,
		scheduleHandler:                     scheduleHandler,
		publicHolidayHandler:                publicHolidayHandler,
		holidayAvailabilityHandler:          holidayAvailabilityHandler,
		engagementAllocationViewHandler:     engagementAllocationViewHandler,
		rotaGenerateHandler:                 rotaGenerateHandler,
		rotaAccessHandler:                   rotaAccessHandler,
		caseEscalationAccessHandler:         caseEscalationAccessHandler,
		scheduleReminderHandler:             scheduleReminderHandler,
		rotaReminderSettingsHandler:         rotaReminderSettingsHandler,
		rotaReminderRequestHandler:          rotaReminderRequestHandler,
		teamMemberHandler:                   teamMemberHandler,
		skillHandler:                        skillHandler,
		pagingChainHandler:                  pagingChainHandler,
		smeGitIssueAlertHandler:             smeGitIssueAlertHandler,
		smeGitIssueStatusHandler:            smeGitIssueStatusHandler,
		caseGitIssueRecordHandler:           caseGitIssueRecordHandler,
		caseAlertSettingsHandler:            caseAlertSettingsHandler,
		migrationCaseReportHandler:          migrationCaseReportHandler,
		deprecatedProductUsageReportHandler: deprecatedProductUsageReportHandler,
		longOpenCaseReportHandler:           longOpenCaseReportHandler,
		mttrReportHandler:                   mttrReportHandler,
		runbookHandler:                      runbookHandler,
		portalBannerHandler:                 portalBannerHandler,
		productCatalogHandler:               productCatalogHandler,
		productRegressionReportHandler:      productRegressionReportHandler,
		eolProductUsageReportHandler:        eolProductUsageReportHandler,
		slaBreachReportHandler:              slaBreachReportHandler,
		customerHealthHandler:               customerHealthHandler,
		accountHandler:                      accountHandler,
		teamHandler:                         teamHandler,
		groupDetailHandler:                  groupDetailHandler,
		salesforceEventHandler:              salesforceEventHandler,
		salesforcePartnerHandler:            salesforcePartnerHandler,
		salesforceAccountRefreshHandler:     salesforceAccountRefreshHandler,
		acpReopenCheckHandler:               acpReopenCheckHandler,
		membershipRegistrationHandler:       membershipRegistrationHandler,
		onboardingStepHandler:               onboardingStepHandler,
		storedAttachmentHandler:             storedAttachmentHandler,
		projectMembershipHandler:            projectMembershipHandler,
		internalMemberHandler:               internalMemberHandler,
		customerEngagementAllocationHandler: customerEngagementAllocationHandler,
		accountContactHandler:               accountContactHandler,
		opportunityHandler:                  opportunityHandler,
		invoiceHandler:                      invoiceHandler,
		projectOpportunityLinkHandler:       projectOpportunityLinkHandler,
		projectHandler:                      projectHandler,
		projectConsumptionHandler:           projectConsumptionHandler,
		projectContactHandler:               projectContactHandler,
		projectUpdateHandler:                projectUpdateHandler,
		slaDurationPolicyHandler:            slaDurationPolicyHandler,
		projectMetadataHandler:              projectMetadataHandler,
		projectCaseStatsHandler:             projectCaseStatsHandler,
		projectStatsHandler:                 projectStatsHandler,
		productHandler:                      productHandler,
		productVersionHandler:               productVersionHandler,
		deploymentHandler:                   deploymentHandler,
		kbArticleHandler:                    kbArticleHandler,
		kbManagerUserHandler:                kbManagerUserHandler,
		kbManagerGroupHandler:               kbManagerGroupHandler,
		knowledgeBaseHandler:                knowledgeBaseHandler,
		deployedProductHandler:              deployedProductHandler,
		caseSLARecalcHandler:                caseSLARecalcHandler,
		caseHandler:                         caseHandler,
		callRequestHandler:                  callRequestHandler,
		caseGithubIssueHandler:              caseGithubIssueHandler,
		escalationHandler:                   escalationHandler,
		caseEscalationHandler:               caseEscalationHandler,
		changeRequestHandler:                changeRequestHandler,
		timeCardHandler:                     timeCardHandler,
		catalogHandler:                      catalogHandler,
		autoclosureHandler:                  autoclosureHandler,
		logCollectionHandler:                logCollectionHandler,
		feedbackHandler:                     feedbackHandler,
		productVulnerabilityHandler:         productVulnerabilityHandler,
		incidentHandler:                     incidentHandler,
		problemHandler:                      problemHandler,
		incidentTaskHandler:                 incidentTaskHandler,
		conversationHandler:                 conversationHandler,
		outageNotificationHandler:           outageNotificationHandler,
		outageCommunicationHandler:          outageCommunicationHandler,
		outageHandler:                       outageHandler,
		cloudStatusDashboardHandler:         cloudStatusDashboardHandler,
		cloudStatusHandler:                  cloudStatusHandler,
		availabilityHandler:                 availabilityHandler,
		globalHandler:                       globalHandler,
		instanceHandler:                     instanceHandler,
		deploymentAirGapHandler:             deploymentAirGapHandler,
		instanceIngestionHandler:            instanceIngestionHandler,
		itServiceHandler:                    itServiceHandler,
		serviceOfferingHandler:              serviceOfferingHandler,
		groupHandler:                        groupHandler,
		configurationItemHandler:            configurationItemHandler,
		commentHandler:                      commentHandler,
		taskSlaHandler:                      taskSlaHandler,
		taskHandler:                         taskHandler,
		guardCaseID:                         guardCaseID,
		salesforceResyncHandler:             salesforceResyncHandler,
		slaReportHandler:                    slaReportHandler,
		wso2CloudRequestHandler:             wso2CloudRequestHandler,
		wso2CloudMAUHandler:                 wso2CloudMAUHandler,
		standardChangeHandler:               standardChangeHandler,
		approvalRequestHandler:              approvalRequestHandler,
		abtAlertRuleHandler:                 abtAlertRuleHandler,
		incidentAutocloseHandler:            incidentAutocloseHandler,
		activeCaseSvc:                       activeCaseSvc,
		gitInternalsSLA:                     gitInternalsSLA,
		gitInternalsTagRule:                 gitInternalsTagRule,
	}
	registerIntegrationRoutes(mux, d)
	registerAttachmentRoutes(mux, d)
	registerSLARoutes(mux, d)
	registerReportRoutes(mux, d)
	registerTeamScheduleRoutes(mux, d)
	registerSkillRoutes(mux, d)
	registerOperationsRoutes(mux, d)
	registerAccountRoutes(mux, d)
	registerUserRoutes(mux, d)
	registerProjectRoutes(mux, d)
	registerProductRoutes(mux, d)
	registerAnnouncementRoutes(mux, d)
	registerCaseRoutes(mux, d)
	registerKnowledgeBaseRoutes(mux, d)
	registerChangeRequestRoutes(mux, d)
	registerTimeCardRoutes(mux, d)
	registerReferenceRoutes(mux, d)
	registerCommentRoutes(mux, d)
	registerIncidentRoutes(mux, d)
	registerAlertRoutes(mux, d)
	registerWSO2CloudRoutes(mux, d)
	registerProductWorkItemRoutes(mux, d)

	// Token validation always runs -- there is no config flag to disable it.
	// The JWKS must load right here at startup: a wrong URL panics now instead
	// of silently rejecting every token later (same fail-fast posture as
	// apps/csm-portal/backend).
	// Trust the resolved set of issuers (the AUTH_ISSUERS list, or the single
	// legacy AUTH_ISSUER/AUTH_JWKS_URL pair when it is unset) so both the
	// Asgardeo user token and the gateway assertion validate during the
	// transition. UserTokenAudiences stays shared across all of them.
	resolvedIssuers := cfg.ResolvedAuthIssuers()
	authIssuers := make([]auth.IssuerConfig, 0, len(resolvedIssuers))
	for _, iss := range resolvedIssuers {
		authIssuers = append(authIssuers, auth.IssuerConfig{Issuer: iss.Issuer, JWKSURL: iss.JWKSURL, BindByClientID: iss.BindByClientID})
	}
	tokenValidator, err := auth.NewValidator(context.Background(), auth.Config{
		Issuers:            authIssuers,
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

	registerAuditLogRoutes(mux, d)

	// PLG Customer Success Portal. Every repository, service, handler and route
	// it needs is in plg_routes.go — this is the only part of entity-service's
	// own wiring the merge touches.
	//
	// Gated on db != nil like every other Postgres-backed route above.
	if db != nil {
		registerPLGRoutes(mux, db, accessSvc)
	}

	return middleware.CorrelationID(
		middleware.UserAgent(
			middleware.Recovery(
				middleware.Logger(
					middleware.UserIDToken(
						auth.Middleware(tokenValidator)(
							// Timeout wraps the identity lookup too: for an external caller
							// with no cached identity, ResolveScope runs two database
							// queries on the request context, and they must share the
							// same deadline as the handler instead of running unbounded.
							middleware.TimeoutWith(cfg.RequestTimeout, attachmentRequestTimeout)(
								callerIdentityMiddleware(accessSvc)(mux),
							),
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
