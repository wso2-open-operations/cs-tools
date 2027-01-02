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

// The entry point for csm-scheduled-tasks. Unlike every other Go component
// in this repo, this is not a long-running server: Choreo invokes this
// binary fresh on its own Scheduled Task trigger, main runs exactly one
// Engine.Tick over the registered task list, and exits. There is
// deliberately no internal ticker/cron loop here — Choreo's own trigger IS
// the driver (see this component's own CLAUDE.md for the "driver cadence"
// concept).
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/adhocore/gronx"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp"
	acpentity "github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/entity"
	acpnotify "github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/salesentity"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acpexcludedscan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/amusagescan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/announcementpublish"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/auditlog"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/autoclosure"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/availability"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/cloudmau"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/cloudstatus"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/deprecatedusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/deprecatedusagescan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/engine"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/eolusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/eolusagescan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/holidayreminder"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/housekeeping"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/httpsec"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/incidentautoclose"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/ledger"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/longopenreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/migrationreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/migrationscan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/moesif"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/opencases"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/plgoverview"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/plgsignups"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/plgvalidation"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/productdiscussionreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/productdiscussions"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/productdiscussionscan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/queryhours"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/queryhoursreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/registry"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/regressionreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/regressionscan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/rotareminder"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/slabreachreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/slabreachscan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/stalecases"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/teamschedule"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/timecardreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/timecards"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/unresolvedproducts"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/usagerollup"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/worklogreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/worklogsreport"
)

func main() {
	loadDotEnv(".env")
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	// Optional logo/company-name overrides for every email this component
	// sends, across both notify packages (internal/notify's eight report/
	// alert templates, internal/acp/notify's five ACP closure templates).
	// EMAIL_LOGO_DARK_URL and EMAIL_TEMPLATE_COMPANY_NAME are the same names
	// integrations/csm-notification-service uses, reusable verbatim across
	// components; EMAIL_LOGO_LIGHT_URL is this component's own name for its
	// equivalent of that service's EMAIL_LOGO_WHITE_URL. Unset keeps every
	// built-in default. The two logo vars are deliberately separate, not
	// shared, because each package's templates share one fixed header color
	// that needs the opposite logo color to stay visible: internal/notify's
	// eight templates all share a dark navy header (needs a light-colored
	// logo), internal/acp/notify's five all share a light background (needs
	// a dark-colored logo).
	notify.SetLogoURL(os.Getenv("EMAIL_LOGO_LIGHT_URL"))
	acpnotify.SetLogoURL(os.Getenv("EMAIL_LOGO_DARK_URL"))
	companyName := os.Getenv("EMAIL_TEMPLATE_COMPANY_NAME")
	notify.SetCompanyName(companyName)
	acpnotify.SetCompanyName(companyName)

	// An on-demand run (--run-now=<task>, see runnow.go) is parsed first, before
	// anything is built: a bad argument must stop here, never fall through to the
	// schedule. Whether the named task is registered is checked once the tasks are
	// built, and also refuses to start.
	runNow, err := parseRunNowArgs(os.Args[1:])
	if err != nil {
		slog.Error("invalid command line; refusing to start", "err", err)
		os.Exit(1)
	}
	if runNow != nil {
		if err := checkRunNow(runNow, os.Getenv("TRYOUT_TASK")); err != nil {
			slog.Error("run-now refused", "err", err)
			os.Exit(1)
		}
	}

	driverInterval := envDuration("DRIVER_INTERVAL", time.Hour)

	// Shared OAuth2 client credentials — used by the entity-service client
	// below and the email client below it, and by any future service
	// client this component grows. Mirrors
	// integrations/csm-notification-service's own OAUTH2_CLIENT_ID/
	// OAUTH2_CLIENT_SECRET/OAUTH2_TOKEN_URL convention: the real deployments
	// these point at authenticate every caller through the same shared
	// gateway app, scoped per-client via each client's own *_SCOPES var, not
	// a separate per-consumer app. mustEnv even though the email client
	// alone is optional — entity-service is not, and both clients share
	// this one credential set.
	oauthTokenURL := mustEnv("OAUTH2_TOKEN_URL")
	oauthClientID := mustEnv("OAUTH2_CLIENT_ID")
	oauthClientSecret := mustEnv("OAUTH2_CLIENT_SECRET")

	// entity-service is this component's only durable state — see
	// internal/ledger's own doc comment — so a missing CUSTOMER_ENTITY_SERVICE_BASE_URL,
	// or either URL failing httpsec's https-only check, fails startup
	// loudly rather than surfacing as a per-task error later, unlike the
	// email client below.
	entityServiceBaseURL := mustEnv("CUSTOMER_ENTITY_SERVICE_BASE_URL")
	entityServiceScopes := splitComma(os.Getenv("CUSTOMER_ENTITY_SERVICE_SCOPES"))
	ledgerClient, err := ledger.NewClient(ledger.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service client", "err", err)
		os.Exit(1)
	}

	// The unresolved products digest's own client: the same deployment and
	// credentials, one internal-only listing endpoint.
	unresolvedProductsClient, err := unresolvedproducts.NewClient(unresolvedproducts.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service unresolved products client", "err", err)
		os.Exit(1)
	}

	// The migration scan's own client: the same deployment and credentials,
	// a distinct endpoint (GET /reports/migration-cases) with its own
	// timeout.
	migrationReportClient, err := migrationreport.NewClient(migrationreport.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service migration-scan client", "err", err)
		os.Exit(1)
	}

	// The stale cases report's own client (also used by the open cases
	// report's variant): the same deployment and credentials, a distinct
	// endpoint (GET /reports/long-open-cases).
	longOpenReportClient, err := longopenreport.NewClient(longopenreport.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service long-open-cases client", "err", err)
		os.Exit(1)
	}

	// The time card report's own client: the same deployment and credentials,
	// a project search, the project's contacts and GET /projects/{id}/time-cards/report.
	timeCardsClient, err := timecards.NewClient(timecards.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service time-card report client", "err", err)
		os.Exit(1)
	}

	// The deprecated product usage report's own client: the same deployment
	// and credentials, a distinct endpoint (GET
	// /reports/deprecated-product-usage).
	deprecatedUsageReportClient, err := deprecatedusagereport.NewClient(deprecatedusagereport.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service deprecated-product-usage-report client", "err", err)
		os.Exit(1)
	}

	// The query-hour client. Same deployment and credentials; its own
	// client because a recompute walks every opportunity in service and
	// every project linked to each, so it needs minutes rather than the
	// seconds a read allows.
	queryHourClient, err := queryhours.NewClient(queryhours.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service query-hour client", "err", err)
		os.Exit(1)
	}

	// The product regression reports' own client: the same deployment and
	// credentials, a distinct endpoint (GET /reports/product-regressions).
	regressionReportClient, err := regressionreport.NewClient(regressionreport.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service product-regression-report client", "err", err)
		os.Exit(1)
	}

	// The weekly SLA breach report's own client: the same deployment and
	// credentials, a distinct endpoint (GET /reports/sla-breaches).
	slaBreachReportClient, err := slabreachreport.NewClient(slabreachreport.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service sla-breach-report client", "err", err)
		os.Exit(1)
	}

	// The EOL product usage report's own client: the same deployment and
	// credentials, a distinct endpoint (GET /reports/eol-product-usage).
	eolUsageReportClient, err := eolusagereport.NewClient(eolusagereport.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service EOL-product-usage-report client", "err", err)
		os.Exit(1)
	}

	// The CS Worklogs reports' own client. Same deployment and
	// credentials, separate client for the same reason as the others: a
	// distinct endpoint whose timeout differs materially. A weekly report
	// reads every time card in a seven-day window across every delivery
	// team, so it allows ninety seconds.
	worklogReportClient, err := worklogreport.NewClient(worklogreport.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service worklog-report client", "err", err)
		os.Exit(1)
	}

	// The availability sweep's own client. Same deployment and credentials
	// again, and a separate client for the same reason as the others: a
	// distinct endpoint whose timeout differs materially. This one allows
	// five minutes where the neighbouring sweeps allow sixty seconds --
	// ~146 subjects, each with a twelve-month outage query and up to eight
	// rows written, is a normal run here rather than a sign of trouble.
	//
	// *** OFF UNLESS AVAILABILITY_RECALC_ENABLED=true. *** ServiceNow's
	// "Calculate Availability" job still writes service_availability (mirrored
	// in by csm-sync-service), and that table has no unique constraint on a
	// period's natural key: with both running, matching periods can end up
	// with two rows. Turning this on is a paired change with switching
	// ServiceNow's job off -- the same shape as CLOUD_STATUS_ENABLED.
	availabilityEnabled := envBool("AVAILABILITY_RECALC_ENABLED", false)
	var availabilityClient *availability.Client
	if availabilityEnabled {
		availabilityClient, err = availability.NewClient(availability.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service availability client", "err", err)
			os.Exit(1)
		}
	}

	// The audit log upkeep's own client: the same deployment and credentials, one
	// service-only endpoint. Off by default: entity-service needs
	// CSM_AUDIT_LOG_ENABLED=true (else the endpoint answers 404), migration 0295
	// applied and the database role granted EXECUTE on the audit functions first,
	// or every daily run fails.
	auditLogMaintenanceEnabled := envBool("AUDIT_LOG_MAINTENANCE_ENABLED", false)
	var auditLogClient *auditlog.Client
	if auditLogMaintenanceEnabled {
		auditLogClient, err = auditlog.NewClient(auditlog.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service audit log client", "err", err)
			os.Exit(1)
		}
	}

	// The usage rollups' own client: the same deployment and credentials, two
	// internal-only endpoints. Off by default for the reason documented on the
	// task registration below.
	usageRollupEnabled := envBool("USAGE_ROLLUP_ENABLED", false)
	var usageRollupClient *usagerollup.Client
	if usageRollupEnabled {
		usageRollupClient, err = usagerollup.NewClient(usagerollup.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service usage rollup client", "err", err)
			os.Exit(1)
		}
	}

	// PLG signups from Moesif: the Moesif reader and the PLG ingest client.
	// Off by default; MOESIF_API_KEY is required once it is on.
	plgMoesifSyncEnabled := envBool("PLG_MOESIF_SYNC_ENABLED", false)
	plgValidationEnabled := envBool("PLG_REGISTRATION_VALIDATION_ENABLED", false)
	// WSO2 Cloud orgs' monthly active users, counted from the same Moesif.
	cloudMAUEnabled := envBool("WSO2_CLOUD_MAU_ENABLED", false)
	var (
		moesifClient        *moesif.Client
		plgSignupsClient    *plgsignups.Client
		plgValidationClient *plgvalidation.Client
		cloudMAUClient      *cloudmau.Client
		// cloudMAUMoesif reads the same Moesif with its own, longer timeout: one MAU aggregation covers a whole month
		// of events (up to WSO2_CLOUD_MAU_MAX_ORGS buckets, each with a distinct count), far more than a PLG page.
		cloudMAUMoesif *moesif.Client
	)
	if plgMoesifSyncEnabled || plgValidationEnabled || cloudMAUEnabled {
		moesifClient, err = moesif.NewClient(moesif.Config{
			BaseURL: envString("MOESIF_BASE_URL", moesif.DefaultBaseURL),
			APIKey:  mustEnv("MOESIF_API_KEY"),
			Timeout: envDuration("MOESIF_TIMEOUT", 30*time.Second),
		})
		if err != nil {
			slog.Error("failed to construct Moesif client", "err", err)
			os.Exit(1)
		}
		plgSignupsClient, err = plgsignups.NewClient(plgsignups.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service PLG ingest client", "err", err)
			os.Exit(1)
		}
		plgValidationClient, err = plgvalidation.NewClient(plgvalidation.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service PLG validation client", "err", err)
			os.Exit(1)
		}
		if cloudMAUEnabled {
			cloudMAUMoesif, err = moesif.NewClient(moesif.Config{
				BaseURL: envString("MOESIF_BASE_URL", moesif.DefaultBaseURL),
				APIKey:  mustEnv("MOESIF_API_KEY"),
				Timeout: envDuration("WSO2_CLOUD_MAU_MOESIF_TIMEOUT", 2*time.Minute),
			})
			if err != nil {
				slog.Error("failed to construct the WSO2 Cloud MAU Moesif client", "err", err)
				os.Exit(1)
			}
		}
		cloudMAUClient, err = cloudmau.NewClient(cloudmau.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service WSO2 Cloud MAU client", "err", err)
			os.Exit(1)
		}
	}
	// Email domain classification: the owner's email from the Cloud Directory
	// API, the domain to the CSM AI service. Off unless both are configured.
	var (
		plgDirectory  *plgvalidation.RegionalDirectory
		plgClassifier *plgvalidation.AIClient
	)
	if plgValidationEnabled && os.Getenv("CSM_AI_SERVICE_BASE_URL") != "" && os.Getenv("CLOUD_API_BASE_URL") != "" {
		plgClassifier, err = plgvalidation.NewAIClient(plgvalidation.Config{
			BaseURL:      os.Getenv("CSM_AI_SERVICE_BASE_URL"),
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       splitComma(os.Getenv("CSM_AI_SERVICE_SCOPES")),
		})
		if err != nil {
			slog.Error("failed to construct CSM AI service client", "err", err)
			os.Exit(1)
		}
		plgDirectory = newRegionalDirectory()
	} else if plgValidationEnabled {
		slog.Warn("plg registration validation: email classification is off; set CSM_AI_SERVICE_BASE_URL and CLOUD_API_BASE_URL")
	}
	plgCfg, err := validatePLGConfig(os.Getenv, plgMoesifSyncEnabled, plgValidationEnabled)
	if err != nil {
		slog.Error("invalid PLG configuration", "err", err)
		os.Exit(1)
	}

	// Same entity-service deployment and credentials again — a fourth,
	// separate client, as every entity-service endpoint here gets its own:
	// this one's Bearer token must satisfy entity-service's own
	// AUTH_INTERNAL_CLIENT_IDS (AutoPublish is internal-caller-only), a
	// concern specific to this one task, not shared with case search or
	// the scheduled_task_run ledger.
	announcementPublishClient, err := announcementpublish.NewClient(announcementpublish.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("failed to construct entity-service announcement-publish client", "err", err)
		os.Exit(1)
	}

	// Cloud status: a fifth entity-service client, and the first outbound
	// integration this component has -- see internal/cloudstatus's package
	// doc. cloudStatusEnabled is the double-fire guard: ServiceNow's
	// `Cloud Status Event Notification Flow` is still live, and two systems
	// posting the same event to a PUBLIC status page is the most visible
	// possible way to get a cutover wrong. It stays false until that flow is
	// deactivated, and turning it on is a paired change with deactivating it.
	cloudStatusEnabled := envBool("CLOUD_STATUS_ENABLED", false)
	var cloudStatusClient *cloudstatus.Client
	var cloudStatusWebhook *cloudstatus.Webhook
	if cloudStatusEnabled {
		cloudStatusClient, err = cloudstatus.NewClient(cloudstatus.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service cloud-status client", "err", err)
			os.Exit(1)
		}
		// *** A BAD MAP MUST STOP STARTUP, NOT BURN THE RETRY BUDGET. ***
		// parseStringMap returns nil on malformed JSON, and NewWebhook
		// accepts an empty map. With the feature enabled that combination
		// records every pending webhook as a "no dashboard URL" failure, and
		// after cloudStatusMaxAttempts entity-service stops handing the
		// event out -- so one config typo loses every outage event
		// permanently, silently, and unrecoverably. Exiting is the only
		// honest response: the component is being told to publish to a
		// public status page and cannot.
		cloudStatusURLs := parseStringMap("CLOUD_STATUS_WEBHOOK_URLS", os.Getenv("CLOUD_STATUS_WEBHOOK_URLS"))
		if len(cloudStatusURLs) == 0 {
			slog.Error("CLOUD_STATUS_ENABLED is true but CLOUD_STATUS_WEBHOOK_URLS is empty or unparseable",
				"hint", "expected a JSON object of cloud slug to base URL")
			os.Exit(1)
		}
		cloudStatusSecrets := parseStringMap("CLOUD_STATUS_WEBHOOK_SECRETS", os.Getenv("CLOUD_STATUS_WEBHOOK_SECRETS"))
		if len(cloudStatusSecrets) == 0 {
			// Unsigned posts are rejected with 401 by the dashboard, so an
			// empty secret map is the same permanent-loss failure as an
			// empty URL map.
			slog.Error("CLOUD_STATUS_ENABLED is true but CLOUD_STATUS_WEBHOOK_SECRETS is empty or unparseable",
				"hint", `expected a JSON object, e.g. {"default":"Secret <token>"}`)
			os.Exit(1)
		}

		cloudStatusWebhook, err = cloudstatus.NewWebhook(cloudstatus.WebhookConfig{
			BaseURLs: cloudStatusURLs,
			Secrets:  cloudStatusSecrets,
		})
		if err != nil {
			// Unlike the parse helpers, a bad URL here is fatal. The component
			// is being told to post to a public status page; starting up with
			// a URL that failed validation and discovering it at send time is
			// the wrong order to find out.
			slog.Error("failed to construct cloud status webhook poster", "err", err)
			os.Exit(1)
		}
	}

	// Rota reminders: emails to the people rostered on a rotation shift in the
	// Team Schedule. They are turned on and off only on the Team Schedule's
	// Rota Access tab ("CRE rota reminders"): nothing in this component's
	// configuration switches them on, and a family that has never saved the
	// card gets no scheduled reminder (rotareminder.withSettings). The tasks
	// are registered whenever there is an email service to send through, so
	// Send now and "Send a test to me" work without a redeploy; with no
	// EMAIL_BASE_URL nothing could be sent and they are left out.
	rotaRemindersAvailable := strings.TrimSpace(os.Getenv("EMAIL_BASE_URL")) != ""
	var teamScheduleClient *teamschedule.Client
	rotaZone := time.UTC
	if rotaRemindersAvailable {
		teamScheduleClient, err = teamschedule.NewClient(teamschedule.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service team-schedule client", "err", err)
			os.Exit(1)
		}
		rotaZone, err = time.LoadLocation(envString("ROTA_REMINDER_TIME_ZONE", "Asia/Colombo"))
		if err != nil {
			slog.Error("ROTA_REMINDER_TIME_ZONE is not a known time zone", "err", err)
			os.Exit(1)
		}
	} else {
		slog.Info("rota reminders are not registered: EMAIL_BASE_URL is not set, so no reminder could be sent")
	}

	// Case auto-closure: reminders and automatic closure of tickets that sit in
	// Awaiting Info or Solution Proposed with no activity -- see
	// internal/autoclosure's package doc and entity-service's CLAUDE.md, "Case
	// auto-closure". OFF unless AUTOCLOSURE_ENABLED=true: it comments on and
	// closes customers' tickets, so it is never on by accident. this component's client id must be in
	// entity-service's M2M_CLIENT_IDS. entity-service's AUTOCLOSURE_SYSTEM_USER_EMAIL
	// is optional: empty acts as "System user".
	autoclosureEnabled := envBool("AUTOCLOSURE_ENABLED", false)
	var autoclosureClient *autoclosure.Client
	// AUTOCLOSURE_SCHEDULED=false: registered (so --run-now and TRYOUT_TASK find
	// it) but never fired by the engine's tick.
	autoclosureUnscheduled := false
	if autoclosureEnabled {
		autoclosureClient, err = autoclosure.NewClient(autoclosure.ClientConfig{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service auto-closure client", "err", err)
			os.Exit(1)
		}
	}

	// Incident auto-close: closes an incident 14 days after it was resolved --
	// see internal/incidentautoclose's package doc and CLAUDE.md, "Incident
	// auto-close". OFF unless INCIDENT_AUTOCLOSE_ENABLED=true, as for
	// case_autoclosure: it closes incidents, so it is never on by accident, and
	// the first run should be a dry run (INCIDENT_AUTOCLOSE_DRY_RUN=true) whose
	// count is reviewed. This component's client id must be in entity-service's
	// M2M_CLIENT_IDS, and entity-service must run on Postgres
	// (DATA_SOURCE=servicenow answers 503).
	incidentAutocloseEnabled := envBool("INCIDENT_AUTOCLOSE_ENABLED", false)
	var incidentAutocloseClient *incidentautoclose.Client
	var incidentAutocloseCfg incidentautoclose.Config
	// INCIDENT_AUTOCLOSE_SCHEDULED=false: registered (so --run-now and TRYOUT_TASK
	// find it) but not fired by the engine tick, as for case_autoclosure.
	incidentAutocloseUnscheduled := false
	if incidentAutocloseEnabled {
		// A malformed value refuses to start rather than falling back: a mistyped
		// dry run must not become a real one.
		incidentAutocloseCfg, err = incidentautoclose.ConfigFromEnv(os.Getenv)
		if err != nil {
			slog.Error("invalid INCIDENT_AUTOCLOSE_* configuration; refusing to start", "err", err)
			os.Exit(1)
		}
		incidentAutocloseClient, err = incidentautoclose.NewClient(incidentautoclose.ClientConfig{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service incident auto-close client", "err", err)
			os.Exit(1)
		}
	}

	// Global kill switch for every failure alert email — see
	// engine.Engine.AlertsEnabled's own doc comment. Defaults to true (the
	// current always-alert behavior); set to false to go quiet without
	// touching ALERT_RECIPIENTS or any task's SUB_CRON_RECIPIENTS entry.
	alertsEnabled := envBool("ALERTS_ENABLED", true)

	// Standing ops/on-call audience, emailed on every failure for every
	// task in addition to that task's own registry.Task.To/Cc — see
	// engine.Engine.AlertRecipients' own doc comment. The EMAIL_BASE_URL
	// check below covers this list too, once every task's own To is known.
	alertRecipients := splitComma(os.Getenv("ALERT_RECIPIENTS"))
	emailBaseURL := os.Getenv("EMAIL_BASE_URL")

	// Email itself is not required for every deployment — EMAIL_BASE_URL is
	// read with os.Getenv, not mustEnv, matching
	// integrations/csm-notification-service's own
	// internal/notifications.EmailClient. NewClient itself still fails
	// startup if EMAIL_BASE_URL is set but not https. Authenticates with
	// the same shared OAUTH2_* credentials as ledgerClient above, not its
	// own — only BaseURL/Scopes/FromAddress are specific to this client.
	emailClient, err := notify.NewClient(notify.Config{
		BaseURL:      emailBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       splitComma(os.Getenv("EMAIL_SCOPES")),
		FromAddress:  os.Getenv("EMAIL_FROM_ADDRESS"),
	})
	if err != nil {
		slog.Error("failed to construct email client", "err", err)
		os.Exit(1)
	}

	// Shared by both config-driven override maps below — see
	// parseSubCronSchedules/parseSubCronRecipients's own doc comments.
	scheduleOverrides := parseSubCronSchedules(os.Getenv("SUB_CRON_SCHEDULES"))
	recipientOverrides := parseSubCronRecipients(os.Getenv("SUB_CRON_RECIPIENTS"))
	// Debug mail mode is per report -- see notify.ForReport. A task whose
	// SUB_CRON_RECIPIENTS entry carries a "debug" list sends its report to
	// that list only, with [Test copy] in the subject, until the list is
	// removed. Startup names every such task: left in place, a report on
	// trial looks exactly like a quiet week to its real audience.
	if onTrial := tasksWithDebugRecipients(recipientOverrides); len(onTrial) > 0 {
		slog.Warn("debug mail mode is on for these reports: they go to their debug recipients only, with [Test copy] in the subject",
			"tasks", onTrial)
	}

	const housekeepingTaskName = "housekeeping_cleanup"
	housekeepingTo, housekeepingCc := recipientsFor(recipientOverrides, housekeepingTaskName)

	const attachmentRetentionTaskName = "attachment_retention_expire"
	attachmentRetentionTo, attachmentRetentionCc := recipientsFor(recipientOverrides, attachmentRetentionTaskName)

	const attachmentCleanupTaskName = "attachment_upload_cleanup"
	attachmentCleanupTo, attachmentCleanupCc := recipientsFor(recipientOverrides, attachmentCleanupTaskName)

	const availabilityTaskName = "availability_recalculation"
	availabilityTo, availabilityCc := recipientsFor(recipientOverrides, availabilityTaskName)

	const auditLogMaintenanceTaskName = "audit_log_maintenance"
	auditLogMaintenanceTo, auditLogMaintenanceCc := recipientsFor(recipientOverrides, auditLogMaintenanceTaskName)

	const usageRollupDailyTaskName = "usage_rollup_daily"
	usageRollupDailyTo, usageRollupDailyCc := recipientsFor(recipientOverrides, usageRollupDailyTaskName)
	const usageRollupMonthlyTaskName = "usage_rollup_monthly"
	usageRollupMonthlyTo, usageRollupMonthlyCc := recipientsFor(recipientOverrides, usageRollupMonthlyTaskName)
	const plgMoesifSyncTaskName = "plg_moesif_sync"
	plgMoesifSyncTo, plgMoesifSyncCc := recipientsFor(recipientOverrides, plgMoesifSyncTaskName)
	const plgActivationTaskName = "plg_product_activation"
	plgActivationTo, plgActivationCc := recipientsFor(recipientOverrides, plgActivationTaskName)
	const plgValidationTaskName = "plg_registration_validation"
	plgValidationTo, plgValidationCc := recipientsFor(recipientOverrides, plgValidationTaskName)
	const cloudMAUTaskName = "wso2_cloud_mau"
	cloudMAUTo, cloudMAUCc := recipientsFor(recipientOverrides, cloudMAUTaskName)
	const unresolvedProductsTaskName = "unresolved_products_digest"
	unresolvedProductsTo, unresolvedProductsCc := recipientsFor(recipientOverrides, unresolvedProductsTaskName)
	unresolvedProductsEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, unresolvedProductsTaskName))

	const staleCasesTaskName = "stale_cases_report"
	staleCasesTo, staleCasesCc := recipientsFor(recipientOverrides, staleCasesTaskName)
	staleCasesEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, staleCasesTaskName))
	// Fixed, not env-configurable: there's no operational reason to tune this
	// per deployment today. It is the age window asked of entity-service's
	// long-open cases report and named in the mail's subject.
	const staleCaseOlderThanDays = 30

	const openCasesTaskName = "open_cases_report"
	// Where an issue key in a CS Worklogs mail points: the CSM portal,
	// which is where the engineers who receive these reports work. NOT
	// the customer portal -- that is a different audience and most of
	// them cannot even open it. ServiceNow linked into its own agent
	// workspace, the equivalent internal surface, and that URL dies at
	// cutover.
	//
	// Same variable and same path shape as csm-notification-service's
	// recipientlinks resolver, which already builds
	// <CSM_PORTAL_WEB_BASE_URL>/cases/{id} for internal recipients.
	//
	// Default is EMPTY, which renders the keys as plain text: better
	// than linking every engineer at a host nobody configured.
	// Validated like the other outbound URLs, so a typo stops startup
	// rather than producing a mail full of dead links.
	// Where the CS Worklogs audience comes from. "configured" is the
	// default and reproduces the delivered mails; "derived" hands the
	// decision to the team registry and WILL change who receives them,
	// so it is a deliberate switch rather than a fallback. The drift
	// line logged on every send shows the size of that change first.
	worklogRecipientSource, ok := worklogreport.ParseSource(os.Getenv("WORKLOG_RECIPIENTS_SOURCE"))
	if !ok {
		slog.Error("WORKLOG_RECIPIENTS_SOURCE must be configured or derived",
			"value", os.Getenv("WORKLOG_RECIPIENTS_SOURCE"))
		os.Exit(1)
	}

	worklogCaseLinkBase := strings.TrimRight(os.Getenv("CSM_PORTAL_WEB_BASE_URL"), "/")
	if worklogCaseLinkBase != "" {
		if err := httpsec.RequireSecureURL(worklogCaseLinkBase); err != nil {
			slog.Error("invalid CSM_PORTAL_WEB_BASE_URL", "err", err)
			os.Exit(1)
		}
	}

	const queryHoursWeeklyTaskName = "query_hours_weekly_report"
	const queryHoursNoticeTaskName = "query_hours_usage_notifications"
	const worklogsDailyTaskName = "cs_worklogs_daily_report"
	const worklogsWeeklyTaskName = "cs_worklogs_weekly_report"
	openCasesTo, openCasesCc := recipientsFor(recipientOverrides, openCasesTaskName)
	openCasesEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, openCasesTaskName))
	worklogsDailyTo, worklogsDailyCc := recipientsFor(recipientOverrides, worklogsDailyTaskName)
	worklogsWeeklyTo, worklogsWeeklyCc := recipientsFor(recipientOverrides, worklogsWeeklyTaskName)
	worklogsDailySchedule := scheduleFor(scheduleOverrides, worklogsDailyTaskName, "55 3 * * *")
	worklogsWeeklySchedule := scheduleFor(scheduleOverrides, worklogsWeeklyTaskName, "0 16 * * 1")
	worklogsDailyEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, worklogsDailyTaskName))
	worklogsWeeklyEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, worklogsWeeklyTaskName))

	const migrationCaseReportTaskName = "migration_case_report"
	migrationCaseTo, migrationCaseCc := recipientsFor(recipientOverrides, migrationCaseReportTaskName)
	migrationCaseEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, migrationCaseReportTaskName))
	queryHoursWeeklyEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, queryHoursWeeklyTaskName))
	queryHoursNoticeEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, queryHoursNoticeTaskName))
	// The age a migration must reach before the weekly scan lists it. One
	// value, read once: the source report hard-coded its window in three
	// places and the CS team asked for six months in place of three.
	migrationCaseOlderThanDays := int(envDays("MIGRATION_CASE_REPORT_OLDER_THAN_DAYS", 180).Hours() / 24)
	// entity-service caps the age at ten years and answers 400 above it; a
	// larger value would fail every run until corrected, visible only in
	// the failure alerts. Refuse to start instead.
	if migrationCaseOlderThanDays > migrationCaseMaxOlderThanDays {
		slog.Error("MIGRATION_CASE_REPORT_OLDER_THAN_DAYS exceeds the maximum entity-service accepts; refusing to start",
			"value", migrationCaseOlderThanDays, "max", migrationCaseMaxOlderThanDays)
		os.Exit(1)
	}
	// The support portal's case page prefix for the links in the scan
	// (<prefix>/<case number>), the link the scan has always carried.
	// Unset renders the issue keys as plain text; a non-https value
	// refuses to start, as every URL here does.
	migrationCaseLinkBase := strings.TrimRight(os.Getenv("MIGRATION_CASE_REPORT_LINK_BASE_URL"), "/")
	if migrationCaseLinkBase != "" {
		if err := httpsec.RequireSecureURL(migrationCaseLinkBase); err != nil {
			slog.Error("invalid MIGRATION_CASE_REPORT_LINK_BASE_URL", "err", err)
			os.Exit(1)
		}
	}

	// For the query-hour tasks these are ADDITIONS to the derived
	// audience, not the audience itself -- see the package doc.
	queryHoursWeeklyTo, queryHoursWeeklyCc := recipientsFor(recipientOverrides, queryHoursWeeklyTaskName)
	_, queryHoursNoticeCc := recipientsFor(recipientOverrides, queryHoursNoticeTaskName)
	// A single address that replaces every derived audience, for
	// testing against real data without mailing real account owners.
	queryHoursOverride := splitComma(os.Getenv("QUERY_HOURS_RECIPIENT_OVERRIDE"))

	// The monthly product regression reports: one task per business unit
	// (product_regression_report_apim / _iam / _integration), each mailing
	// last month's regression cases for its own products. The product lists
	// are built in (regressionscan.DefaultVariants) and may be replaced per
	// report with PRODUCT_REGRESSION_REPORT_PRODUCTS, a JSON object of
	// report key to product names; a key that names no report, or an empty
	// list, refuses to start rather than mailing an empty report every
	// month.
	regressionVariants, err := regressionscan.ApplyProductOverrides(regressionscan.DefaultVariants(), os.Getenv("PRODUCT_REGRESSION_REPORT_PRODUCTS"))
	if err != nil {
		slog.Error("invalid PRODUCT_REGRESSION_REPORT_PRODUCTS", "err", err)
		os.Exit(1)
	}
	// An optional case page prefix for the links in the reports
	// (<prefix>/<case number>). Unset renders the case ids as plain text,
	// as the source report's PDF did; a non-https value refuses to start,
	// as every URL here does.
	regressionCaseLinkBase := strings.TrimRight(os.Getenv("PRODUCT_REGRESSION_REPORT_LINK_BASE_URL"), "/")
	if regressionCaseLinkBase != "" {
		if err := httpsec.RequireSecureURL(regressionCaseLinkBase); err != nil {
			slog.Error("invalid PRODUCT_REGRESSION_REPORT_LINK_BASE_URL", "err", err)
			os.Exit(1)
		}
	}
	// Default schedule: 09:00 on the 1st in India Standard Time, the hour
	// the reports have always arrived, which is 03:30 UTC (these cron
	// strings are UTC). Each report's schedule and recipients are looked
	// up by its own task name, like every other task here. To and Cc are
	// its SUB_CRON_RECIPIENTS entry: the report goes only to them, and
	// with no "to" the task skips its query and succeeds, as the stale and
	// open case reports do. A month with no regression cases sends nothing
	// (the source report omitted itself when empty).
	//
	// registry.Task.To/Cc are left nil DELIBERATELY, as for the migration
	// scan: the engine mails task.To plus ALERT_RECIPIENTS on every failed
	// attempt, and a failed period is retried on every tick. The audience
	// is business unit mail groups; an entity-service outage must not send
	// them an hourly FAILED notice. Failures go to ALERT_RECIPIENTS alone.
	// Because To is nil, the EMAIL_BASE_URL check below cannot see these
	// tasks' own audiences; regressionTasksWithRecipients carries them
	// there, so a deployment that names readers but no email service still
	// refuses to start instead of failing silently on the 1st.
	var regressionTasks []registry.Task
	var regressionTasksWithRecipients []string
	for _, v := range regressionVariants {
		name := regressionscan.TaskName(v)
		to, cc := recipientsFor(recipientOverrides, name)
		if len(to) > 0 {
			regressionTasksWithRecipients = append(regressionTasksWithRecipients, name)
		}
		v, to, cc := v, to, cc
		regressionTasks = append(regressionTasks, registry.Task{
			Name:     name,
			Schedule: scheduleFor(scheduleOverrides, name, "30 3 1 * *"),
			Handler: regressionscan.SendReport(regressionReportClient,
				notify.ForReport(emailClient, debugFor(recipientOverrides, name)),
				v, to, cc, regressionCaseLinkBase, alertsEnabled),
			// --recipients/--cc of a manual run-now only; see reportRunNow.
			RunNowFlags: reportRunNowFlags,
			RunNowNarrow: reportRunNow(notify.ForReport(emailClient, debugFor(recipientOverrides, name)), emailClient,
				func(email notify.Sender, rec []string) func(ctx context.Context) error {
					return regressionscan.SendReport(regressionReportClient, email,
						v, orRecipients(to, rec), cc, regressionCaseLinkBase, alertsEnabled)
				}),
		})
	}

	// The monthly EOL product usage report: the customers still running a
	// product version past its EOL date in an active Primary Production
	// deployment, mailed on the first Monday of the month at 10:00 IST
	// (04:30 UTC; the schedule fires every Monday and the handler sends only
	// on the 1st to the 7th). To is its SUB_CRON_RECIPIENTS "to" (the CS
	// leadership group) plus every listed account's manager and technical
	// owner; with no "to" the task skips and succeeds. A month with no EOL
	// usage still sends a short note to the configured to/cc.
	//
	// registry.Task.To/Cc are left nil DELIBERATELY, as for the regression
	// reports: failures go to ALERT_RECIPIENTS alone, never to the account
	// managers on every retry. eolUsageTaskWithRecipients carries its
	// audience to the EMAIL_BASE_URL check below for the same reason.
	//
	// EOL_USAGE_REPORT_PORTAL_BASE_URL optionally links account and project
	// names to their CSM portal pages (<base>/customers/accounts/<id>); a
	// non-https value refuses to start, as every URL here does. Unset, the
	// report uses CSM_PORTAL_WEB_BASE_URL (worklogCaseLinkBase above, already
	// checked), the portal URL every other report here links to.
	eolUsagePortalBase := strings.TrimRight(os.Getenv("EOL_USAGE_REPORT_PORTAL_BASE_URL"), "/")
	if eolUsagePortalBase != "" {
		if err := httpsec.RequireSecureURL(eolUsagePortalBase); err != nil {
			slog.Error("invalid EOL_USAGE_REPORT_PORTAL_BASE_URL", "err", err)
			os.Exit(1)
		}
	}
	eolUsagePortalBase = reportPortalBase(eolUsagePortalBase, worklogCaseLinkBase)
	eolUsageTo, eolUsageCc := recipientsFor(recipientOverrides, eolusagescan.TaskName)
	var eolUsageTaskWithRecipients []string
	if len(eolUsageTo) > 0 {
		eolUsageTaskWithRecipients = append(eolUsageTaskWithRecipients, eolusagescan.TaskName)
	}
	eolUsageEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, eolusagescan.TaskName))
	eolUsageSchedule := scheduleFor(scheduleOverrides, eolusagescan.TaskName, eolusagescan.DefaultSchedule)
	// EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS (comma-separated, e.g.
	// "wso2.com") limits the account managers and technical owners added to
	// the report's To list to those email domains; unset adds every valid
	// address (see eolusagescan.Options.AllowedRecipientDomains).
	eolUsageOptions := eolusagescan.Options{PortalBaseURL: eolUsagePortalBase, EmailsEnabled: alertsEnabled,
		AllowedRecipientDomains: splitComma(os.Getenv("EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS"))}
	// A scheduled run (and its retries) takes its date from the period the
	// engine claimed (schedule.PeriodFromContext); Anchor is the fallback for
	// a run outside the engine, such as a tryout. A run-now below keeps the
	// clock.
	eolUsageScheduled := eolUsageOptions
	eolUsageScheduled.Anchor = periodStart(eolUsageSchedule)
	eolUsageTask := registry.Task{
		Name:     eolusagescan.TaskName,
		Schedule: eolUsageSchedule,
		Handler:  eolusagescan.SendReport(eolUsageReportClient, eolUsageEmail, eolUsageTo, eolUsageCc, eolUsageScheduled),
		// --recipients/--cc of a manual run-now only; see reportRunNow. A
		// run-now sends whatever the date: it is asked for on purpose.
		RunNowFlags: reportRunNowFlags,
		RunNowNarrow: reportRunNow(eolUsageEmail, emailClient,
			func(email notify.Sender, rec []string) func(ctx context.Context) error {
				opts := eolUsageOptions
				opts.AnyDay = true
				return eolusagescan.SendReport(eolUsageReportClient, email, orRecipients(eolUsageTo, rec), eolUsageCc, opts)
			}),
	}

	// The weekly SLA breach reports: last week's breached clocks on the
	// covered SLA definitions. There are TWO source reports, separate
	// definitions with different stage and onboarding-status filters, so
	// each variant is its own task and its own email.
	//
	// Default schedule 10:00 Monday India Standard Time, from the source
	// scheduled report (Run Weekly, Mon, Time 10:00:00). Its Time zone
	// field reads "-- None --", meaning the ServiceNow instance's own
	// default; that default is IST, confirmed with the report's owner
	// rather than assumed. These cron strings are UTC, so 10:00 IST is
	// 30 4 * * 1. Audience, schedule and the debug divert all resolve by
	// task name like every other report.
	//
	// registry.Task.To/Cc are left nil DELIBERATELY, for the same reason
	// the regression reports leave them nil: the engine mails task.To on
	// every failed attempt and retries a failed period every tick, and
	// the audience here is leadership mail groups. Failures go to
	// ALERT_RECIPIENTS alone; the tasks are carried to the EMAIL_BASE_URL
	// check by name instead.
	slaBreachDefinitions := slabreachscan.Definitions()
	slaBreachCaseLinkBase := strings.TrimRight(os.Getenv("SLA_BREACH_REPORT_LINK_BASE_URL"), "/")
	if slaBreachCaseLinkBase != "" {
		if err := httpsec.RequireSecureURL(slaBreachCaseLinkBase); err != nil {
			slog.Error("invalid SLA_BREACH_REPORT_LINK_BASE_URL", "err", err)
			os.Exit(1)
		}
	}
	for _, v := range []slabreachscan.Variant{slabreachscan.CREVariant(), slabreachscan.OnboardingVariant()} {
		v = slabreachscan.ApplyStageOverride(v)
		name := slabreachscan.TaskName(v)
		to, cc := recipientsFor(recipientOverrides, name)
		if len(to) > 0 {
			regressionTasksWithRecipients = append(regressionTasksWithRecipients, name)
		}
		v, to, cc := v, to, cc
		regressionTasks = append(regressionTasks, registry.Task{
			Name:     name,
			Schedule: scheduleFor(scheduleOverrides, name, "30 4 * * 1"),
			Handler: slabreachscan.SendReport(slaBreachReportClient,
				notify.ForReport(emailClient, debugFor(recipientOverrides, name)),
				v, slaBreachDefinitions, to, cc, slaBreachCaseLinkBase, alertsEnabled, time.Time{}),
			// --from-date/--to-date name the week, --recipients/--cc the
			// audience, of a manual run-now only; see slaBreachRunNow.
			RunNowFlags: slaBreachRunNowFlags,
			RunNowNarrow: slaBreachRunNow(notify.ForReport(emailClient, debugFor(recipientOverrides, name)), emailClient,
				func(email notify.Sender, week time.Time, rec []string) func(ctx context.Context) error {
					return slabreachscan.SendReport(slaBreachReportClient, email,
						v, slaBreachDefinitions, orRecipients(to, rec), cc,
						slaBreachCaseLinkBase, alertsEnabled, week)
				}),
		})
	}

	productDiscussionReportsEnabled := envBool("PRODUCT_DISCUSSION_REPORTS_ENABLED", false)
	// The weekly and monthly product discussion reports (git internals): one
	// all-products mail to this task's SUB_CRON_RECIPIENTS plus one per product
	// lead, from entity-service's GET /reports/product-discussions. OFF unless
	// PRODUCT_DISCUSSION_REPORTS_ENABLED=true; it needs entity-service with
	// GIT_INTERNALS_ENABLED=true (else the routes are a 404 and a run logs and
	// does nothing). See this component's CLAUDE.md, "Product discussion reports".
	if productDiscussionReportsEnabled {
		linkBase := strings.TrimRight(os.Getenv("PRODUCT_DISCUSSION_REPORT_LINK_BASE_URL"), "/")
		if linkBase != "" {
			if err := httpsec.RequireSecureURL(linkBase); err != nil {
				slog.Error("invalid PRODUCT_DISCUSSION_REPORT_LINK_BASE_URL", "err", err)
				os.Exit(1)
			}
		}
		productDiscussionReportClient, err := productdiscussionreport.NewClient(productdiscussionreport.Config{
			BaseURL:      entityServiceBaseURL,
			TokenURL:     oauthTokenURL,
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
			Scopes:       entityServiceScopes,
		})
		if err != nil {
			slog.Error("failed to construct entity-service product-discussion-report client", "err", err)
			os.Exit(1)
		}
		leadDomains, err := productdiscussionscan.ParseLeadDomains(os.Getenv("PRODUCT_DISCUSSION_REPORT_LEAD_DOMAINS"))
		if err != nil {
			slog.Error("invalid PRODUCT_DISCUSSION_REPORT_LEAD_DOMAINS; refusing to start", "err", err)
			os.Exit(1)
		}
		pdTasks, pdWithRecipients := productDiscussionReportTasks(productDiscussionReportClient, emailClient, linkBase, alertsEnabled,
			scheduleOverrides, recipientOverrides, leadDomains)
		regressionTasks = append(regressionTasks, pdTasks...)
		regressionTasksWithRecipients = append(regressionTasksWithRecipients, pdWithRecipients...)
	}

	// The monthly time card report: each project in TIME_CARD_REPORT_PROJECT_KEYS
	// gets last calendar month's approved effort per case, mailed to the
	// project's contacts (one mail each, so customers never see one another's
	// address). Unset or empty keys make the task a logged no-op, so nothing is
	// sent until a deployment names its projects. SUB_CRON_RECIPIENTS' to/cc for
	// this task are the FAILURE alert recipients only, as for every task; the
	// report audience is the projects' contacts.
	timeCardProjectKeys := timecardreport.ParseProjectKeys(os.Getenv("TIME_CARD_REPORT_PROJECT_KEYS"))
	timeCardTo, timeCardCc := recipientsFor(recipientOverrides, timecardreport.TaskName)
	timeCardEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, timecardreport.TaskName))
	timeCardSchedule := scheduleFor(scheduleOverrides, timecardreport.TaskName, "30 5 2 * *")
	if len(timeCardProjectKeys) > 0 {
		// Its audience is not task.To, so the EMAIL_BASE_URL check below
		// cannot see it; carry it there by name.
		regressionTasksWithRecipients = append(regressionTasksWithRecipients, timecardreport.TaskName)
	}

	const publishScheduledAnnouncementsTaskName = "publish_scheduled_announcements"
	publishScheduledAnnouncementsTo, publishScheduledAnnouncementsCc := recipientsFor(recipientOverrides, publishScheduledAnnouncementsTaskName)

	// The monthly deprecated product usage report: the customers running a
	// product version whose support status is Deprecated in an active
	// Primary Production deployment, mailed on the first Monday of the month
	// at 10:00 IST (04:30 UTC; the schedule fires every Monday and the handler
	// sends only when its run's Monday is the 1st to the 7th). To is its
	// SUB_CRON_RECIPIENTS "to" (the CS leadership group) plus every listed
	// account's manager and technical owner; with no "to" the task skips and
	// succeeds. A month with no deprecated usage still sends a short note to
	// the configured to/cc.
	//
	// registry.Task.To/Cc are left nil DELIBERATELY, as for the regression
	// reports: failures go to ALERT_RECIPIENTS alone, never to the account
	// managers on every retry. That also hides its audience from the
	// EMAIL_BASE_URL check further below, so it is checked here.
	//
	// DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL optionally links account and
	// project names to their CSM portal pages (<base>/customers/accounts/<id>);
	// a non-https value refuses to start, as every URL here does. Unset, the
	// report uses CSM_PORTAL_WEB_BASE_URL (worklogCaseLinkBase, already checked).
	deprecatedUsagePortalBase := strings.TrimRight(os.Getenv("DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL"), "/")
	if deprecatedUsagePortalBase != "" {
		if err := httpsec.RequireSecureURL(deprecatedUsagePortalBase); err != nil {
			slog.Error("invalid DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL", "err", err)
			os.Exit(1)
		}
	}
	deprecatedUsagePortalBase = reportPortalBase(deprecatedUsagePortalBase, worklogCaseLinkBase)
	deprecatedUsageTo, deprecatedUsageCc := recipientsFor(recipientOverrides, deprecatedusagescan.TaskName)
	if alertsEnabled && emailBaseURL == "" && len(deprecatedUsageTo) > 0 {
		slog.Error("the deprecated product usage report has recipients but EMAIL_BASE_URL is not set; refusing to start since the report could never be sent",
			"task", deprecatedusagescan.TaskName)
		os.Exit(1)
	}
	deprecatedUsageEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, deprecatedusagescan.TaskName))
	deprecatedUsageSchedule := scheduleFor(scheduleOverrides, deprecatedusagescan.TaskName, deprecatedusagescan.DefaultSchedule)
	// DEPRECATED_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS (comma-separated,
	// e.g. "wso2.com") limits the account managers and technical owners
	// added to the report's To list to those email domains; unset adds every
	// valid address (see deprecatedusagescan.Options.AllowedRecipientDomains).
	deprecatedUsageOptions := deprecatedusagescan.Options{PortalBaseURL: deprecatedUsagePortalBase, EmailsEnabled: alertsEnabled,
		AllowedRecipientDomains: splitComma(os.Getenv("DEPRECATED_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS"))}
	// A scheduled run (and its retries) decides "first Monday" from the
	// period the engine claimed (schedule.PeriodFromContext; Anchor is the
	// fallback outside the engine, such as a tryout) and is dated the day it
	// runs; a run-now below sends on any day.
	deprecatedUsageScheduled := deprecatedUsageOptions
	deprecatedUsageScheduled.Anchor = periodStart(deprecatedUsageSchedule)
	deprecatedUsageTask := registry.Task{
		Name:     deprecatedusagescan.TaskName,
		Schedule: deprecatedUsageSchedule,
		Handler:  deprecatedusagescan.SendReport(deprecatedUsageReportClient, deprecatedUsageEmail, deprecatedUsageTo, deprecatedUsageCc, deprecatedUsageScheduled),
		// --recipients/--cc of a manual run-now only; see reportRunNow. A
		// run-now sends whatever the date: it is asked for on purpose.
		RunNowFlags: reportRunNowFlags,
		RunNowNarrow: reportRunNow(deprecatedUsageEmail, emailClient,
			func(email notify.Sender, rec []string) func(ctx context.Context) error {
				opts := deprecatedUsageOptions
				opts.AnyDay = true
				return deprecatedusagescan.SendReport(deprecatedUsageReportClient, email, orRecipients(deprecatedUsageTo, rec), deprecatedUsageCc, opts)
			}),
	}

	// The monthly per-account-manager EOL and deprecated product usage
	// emails (internal/amusagescan): the two reports above, regrouped so each
	// account manager gets only their own customer accounts, plus one email
	// listing the accounts with no usable account manager. That email goes
	// only to ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS (comma-separated),
	// which is also the switch: unset, the task does nothing. The task's
	// SUB_CRON_RECIPIENTS "to" (optional) is added to the To of every account
	// manager's email beside the manager, and its "cc" (optional) is copied on
	// them; neither is on the no-account-manager email. Account and project
	// links reuse EOL_USAGE_REPORT_PORTAL_BASE_URL.
	//
	// ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS (comma-separated)
	// is the guardrail against mailing a customer list to an outside party: an
	// account manager whose address (from the CSM user row) is not in one of
	// these domains is not mailed, and that manager's accounts go in the
	// no-account-manager email instead. The email service is not relied on to
	// filter anything. Unset, the EOL report's
	// EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS applies, so the guardrail is
	// not lost by forgetting the new name; with neither, startup refuses (fail closed). The
	// configured lists (the no-AM recipients, "to", "cc") are not filtered.
	//
	// registry.Task.To/Cc stay nil, as for the full reports: failures alert ALERT_RECIPIENTS alone, never every account manager.
	amUsageTo, amUsageCc := recipientsFor(recipientOverrides, amusagescan.TaskName)
	amUsageRecipients := amusagescan.Recipients{
		NoAccountManager: splitComma(os.Getenv("ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS")),
		To:               amUsageTo, Cc: amUsageCc,
	}
	if alertsEnabled && emailBaseURL == "" && len(amUsageRecipients.NoAccountManager) > 0 {
		slog.Error("the account manager product usage report has recipients but EMAIL_BASE_URL is not set; refusing to start since the report could never be sent",
			"task", amusagescan.TaskName)
		os.Exit(1)
	}
	amUsageEmail := notify.ForReport(emailClient, debugFor(recipientOverrides, amusagescan.TaskName))
	amUsageSchedule := scheduleFor(scheduleOverrides, amusagescan.TaskName, amusagescan.DefaultSchedule)
	amUsageDomains := amUsageAllowedDomains(os.Getenv("ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS"),
		os.Getenv("EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS"))
	// Fail closed: the domain list is what keeps customer data from being
	// mailed to an outside address on a CSM user row, so the task never runs
	// without one.
	if len(amUsageRecipients.NoAccountManager) > 0 && len(amUsageDomains) == 0 {
		slog.Error("the account manager product usage report is on (ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS) but no recipient domain list is set; refusing to start: set ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS",
			"task", amusagescan.TaskName)
		os.Exit(1)
	}
	amUsageOptions := amusagescan.Options{PortalBaseURL: eolUsagePortalBase, EmailsEnabled: alertsEnabled,
		AllowedRecipientDomains: amUsageDomains}
	amUsageScheduled := amUsageOptions
	amUsageScheduled.Anchor = periodStart(amUsageSchedule)
	amUsageTask := registry.Task{
		Name:     amusagescan.TaskName,
		Schedule: amUsageSchedule,
		Handler:  amusagescan.SendReport(eolUsageReportClient, deprecatedUsageReportClient, amUsageEmail, amUsageRecipients, amUsageScheduled),
		// --recipients/--cc of a manual run-now redirect every email of the
		// run (see reportRunNow); --managers sends only those managers'
		// emails, for real (see amusagescan.Options.OnlyManagers).
		RunNowFlags: amUsageRunNowFlags,
		RunNowNarrow: amUsageRunNow(amUsageEmail, emailClient,
			func(email notify.Sender, rec, managers []string) func(ctx context.Context) error {
				opts := amUsageOptions
				opts.AnyDay = true
				opts.OnlyManagers = managers
				r := amUsageRecipients
				r.NoAccountManager = orRecipients(r.NoAccountManager, rec)
				return amusagescan.SendReport(eolUsageReportClient, deprecatedUsageReportClient, email, r, opts)
			}),
	}

	const autoclosureTaskName = "case_autoclosure"
	autoclosureTo, autoclosureCc := recipientsFor(recipientOverrides, autoclosureTaskName)

	const incidentAutocloseTaskName = "incident_autoclose"
	incidentAutocloseTo, incidentAutocloseCc := recipientsFor(recipientOverrides, incidentAutocloseTaskName)

	const cloudStatusTaskName = "cloud_status_webhooks"
	cloudStatusTo, cloudStatusCc := recipientsFor(recipientOverrides, cloudStatusTaskName)

	const rotaWeekdayTaskName = "rota_weekday_reminder"
	rotaWeekdayTo, rotaWeekdayCc := recipientsFor(recipientOverrides, rotaWeekdayTaskName)
	const rotaMondayTaskName = "rota_monday_reminder"
	rotaMondayTo, rotaMondayCc := recipientsFor(recipientOverrides, rotaMondayTaskName)
	const rotaWeekendTaskName = "rota_weekend_notice"
	rotaWeekendTo, rotaWeekendCc := recipientsFor(recipientOverrides, rotaWeekendTaskName)
	const rotaWeekendReminderTaskName = "rota_weekend_reminder"
	rotaWeekendReminderTo, rotaWeekendReminderCc := recipientsFor(recipientOverrides, rotaWeekendReminderTaskName)
	const rotaMarkCheckTaskName = "rota_weekday_mark_check"
	rotaMarkCheckTo, rotaMarkCheckCc := recipientsFor(recipientOverrides, rotaMarkCheckTaskName)
	const rotaManualTaskName = "rota_manual_reminder"
	rotaManualTo, rotaManualCc := recipientsFor(recipientOverrides, rotaManualTaskName)
	const holidayReminderTaskName = "holiday_availability_reminder"
	holidayReminderTo, holidayReminderCc := recipientsFor(recipientOverrides, holidayReminderTaskName)

	// Attachment retention: removes the files of work items that have been closed for
	// ATTACHMENT_RETENTION_DAYS. It deletes customers' files, so it is OFF unless
	// ATTACHMENT_RETENTION_ENABLED=true and it starts as a dry run: review the count in
	// the log, then set ATTACHMENT_RETENTION_DRY_RUN=false. This component's client id
	// must be in entity-service's M2M_CLIENT_IDS.
	attachmentRetentionEnabled := envBool("ATTACHMENT_RETENTION_ENABLED", false)
	attachmentRetentionCfg := housekeeping.AttachmentRetentionConfig{
		ClosedForDays: envInt("ATTACHMENT_RETENTION_DAYS", 90),
		BatchSize:     envInt("ATTACHMENT_RETENTION_BATCH_SIZE", 100),
		DryRun:        envBool("ATTACHMENT_RETENTION_DRY_RUN", true),
	}
	// entity-service refuses fewer than 30 days; failing here is clearer than alerting every night.
	if attachmentRetentionEnabled && attachmentRetentionCfg.ClosedForDays < 30 {
		slog.Error("ATTACHMENT_RETENTION_DAYS must be at least 30; refusing to start", "value", attachmentRetentionCfg.ClosedForDays)
		os.Exit(1)
	}

	tasks := []registry.Task{
		// This component's first real sub-cron: deletes rows from
		// entity-service's scheduled_task_run table that succeeded or were
		// superseded ("fully omitted after retrying") more than
		// HOUSEKEEPING_RETENTION_DAYS ago — see internal/housekeeping's own
		// doc comment. Default schedule is daily at 03:00, a low-traffic hour
		// assuming the deployment runs with TZ=UTC (see
		// internal/schedule.PeriodKey's own doc comment — cron expressions
		// have no timezone of their own); override via SUB_CRON_SCHEDULES if
		// needed.
		{
			Name:     housekeepingTaskName,
			Schedule: scheduleFor(scheduleOverrides, housekeepingTaskName, "0 3 * * *"),
			Handler:  housekeeping.CleanupResolvedRuns(ledgerClient, envDays("HOUSEKEEPING_RETENTION_DAYS", 30)),
			To:       housekeepingTo,
			Cc:       housekeepingCc,
		},
		// Asks entity-service to clean up abandoned attachment uploads and unlinked
		// comment images and report drafts (see internal/housekeeping).
		// Daily at 03:30, after housekeeping_cleanup.
		{
			Name:     attachmentCleanupTaskName,
			Schedule: scheduleFor(scheduleOverrides, attachmentCleanupTaskName, "30 3 * * *"),
			Handler:  housekeeping.CleanupAttachmentUploads(ledgerClient),
			To:       attachmentCleanupTo,
			Cc:       attachmentCleanupCc,
		},
		// Emails staleCasesTo/Cc the long-open cases report (cases open more
		// than staleCaseOlderThanDays, in two tables) fetched from
		// entity-service; see internal/stalecases's own doc comment. Sends
		// nothing (but still succeeds) if staleCasesTo is empty, i.e. this task
		// isn't mentioned in SUB_CRON_RECIPIENTS, or if both tables are empty.
		// Default schedule is daily at 07:00 (again, TZ=UTC-dependent; see
		// above), ahead of most business hours; override via
		// SUB_CRON_SCHEDULES if needed.
		{
			Name:     staleCasesTaskName,
			Schedule: scheduleFor(scheduleOverrides, staleCasesTaskName, "0 7 * * *"),
			Handler: stalecases.SendReport(longOpenReportClient, staleCasesEmail,
				staleCaseOlderThanDays, staleCasesTo, staleCasesCc, worklogCaseLinkBase, alertsEnabled),
			To: staleCasesTo,
			Cc: staleCasesCc,
			// --recipients/--cc of a manual run-now only; see reportRunNow.
			RunNowFlags: reportRunNowFlags,
			RunNowNarrow: reportRunNow(staleCasesEmail, emailClient,
				func(email notify.Sender, rec []string) func(ctx context.Context) error {
					return stalecases.SendReport(longOpenReportClient, email,
						staleCaseOlderThanDays, orRecipients(staleCasesTo, rec), staleCasesCc, worklogCaseLinkBase, alertsEnabled)
				}),
		},
		// Products that deployment nodes report but the product catalogue does not
		// know -- ServiceNow emailed one fixed address on every such miss. Daily, to
		// this task's SUB_CRON_RECIPIENTS entry; a no-op until recipients are set, and
		// silent on a day with nothing to report. The window matches the daily
		// schedule, so change both together.
		{
			Name:     unresolvedProductsTaskName,
			Schedule: scheduleFor(scheduleOverrides, unresolvedProductsTaskName, "0 6 * * *"),
			Handler: unresolvedproducts.SendDigest(unresolvedProductsClient, unresolvedProductsEmail,
				24*time.Hour, unresolvedProductsTo, unresolvedProductsCc, alertsEnabled, time.Now),
			To: unresolvedProductsTo,
			Cc: unresolvedProductsCc,
			// --recipients/--cc of a manual run-now only; see reportRunNow.
			RunNowFlags: reportRunNowFlags,
			RunNowNarrow: reportRunNow(unresolvedProductsEmail, emailClient,
				func(email notify.Sender, rec []string) func(ctx context.Context) error {
					return unresolvedproducts.SendDigest(unresolvedProductsClient, email,
						24*time.Hour, orRecipients(unresolvedProductsTo, rec), unresolvedProductsCc, alertsEnabled, time.Now)
				}),
		},
		// Emails openCasesTo/Cc a report of every case created before
		// yesterday that's still in "open" state (nobody has moved it out of
		// initial triage) — see internal/opencases's own doc comment. Sends
		// nothing (but still succeeds) if openCasesTo is empty or there are no
		// such cases. Default schedule is daily at 03:30 UTC, which is 09:00
		// in Colombo, when the original report goes out (again,
		// TZ=UTC-dependent — see above); override via SUB_CRON_SCHEDULES if
		// needed.
		{
			Name:     openCasesTaskName,
			Schedule: scheduleFor(scheduleOverrides, openCasesTaskName, "30 3 * * *"),
			Handler:  opencases.SendReport(longOpenReportClient, openCasesEmail, openCasesTo, openCasesCc, worklogCaseLinkBase, alertsEnabled),
			To:       openCasesTo,
			Cc:       openCasesCc,
			// --recipients/--cc of a manual run-now only; see reportRunNow.
			RunNowFlags: reportRunNowFlags,
			RunNowNarrow: reportRunNow(openCasesEmail, emailClient,
				func(email notify.Sender, rec []string) func(ctx context.Context) error {
					return opencases.SendReport(longOpenReportClient, email, orRecipients(openCasesTo, rec), openCasesCc, worklogCaseLinkBase, alertsEnabled)
				}),
		},
		// Emails the weekly migration case scan — see internal/migrationscan's
		// own doc comment. The audience is the mail groups of the teams
		// entity-service is configured with, plus this task's own
		// SUB_CRON_RECIPIENTS entry; an empty audience fails the run so it is
		// noticed. Default schedule is Sunday 22:30 UTC, which is Monday
		// 04:00 in Colombo, the hour the scan has always arrived; override
		// via SUB_CRON_SCHEDULES if needed.
		//
		// To and Cc are left nil DELIBERATELY: the engine mails task.To plus
		// ALERT_RECIPIENTS on every failed attempt, and a failed period is
		// retried on every tick for a week. The report audience is several
		// team mail groups; an entity-service outage must not send them an
		// hourly FAILED notice. Failures go to ALERT_RECIPIENTS alone.
		{
			Name:     migrationCaseReportTaskName,
			Schedule: scheduleFor(scheduleOverrides, migrationCaseReportTaskName, "30 22 * * 0"),
			Handler: migrationscan.SendReport(migrationReportClient, migrationCaseEmail,
				migrationCaseOlderThanDays, migrationCaseTo, migrationCaseCc, migrationCaseLinkBase, alertsEnabled),
			// --recipients/--cc of a manual run-now only; see reportRunNow. The
			// scheduled handler above is untouched.
			RunNowFlags: reportRunNowFlags,
			RunNowNarrow: reportRunNow(migrationCaseEmail, emailClient,
				func(email notify.Sender, rec []string) func(ctx context.Context) error {
					return migrationscan.SendReport(migrationReportClient, email,
						migrationCaseOlderThanDays, orRecipients(migrationCaseTo, rec), migrationCaseCc, migrationCaseLinkBase, alertsEnabled)
				}),
		},
		// The CS Worklogs reports. Both default schedules are the times
		// ServiceNow actually sends at, expressed in UTC because these
		// cron strings are UTC: WeeklyReportAutomation V2 triggers Monday
		// 16:00 UTC, which is 21:30 Asia/Colombo and the timestamp on the
		// delivered weekly mail; the daily one arrives 09:25 Colombo,
		// which is 03:55 UTC. The REPORTED range is derived in
		// Asia/Colombo regardless -- see worklogsreport.ReportTimezone --
		// because at 03:55 UTC the two zones disagree about which day
		// "yesterday" is.
		//
		// Recipients come from SUB_CRON_RECIPIENTS and the two lists are
		// NOT the same: the delivered mails have different audiences,
		// with group addresses in To on the daily and in Cc on the
		// weekly. Sends nothing (but still succeeds) if the To list is
		// empty.
		//
		// To and Cc are left nil DELIBERATELY. The engine mails
		// task.To plus ALERT_RECIPIENTS on every failed attempt, and a
		// failed period is retried on every tick until the next
		// firing. These two audiences are the whole CS leadership plus
		// several distribution lists, so an entity-service outage
		// would send them an hourly FAILED notice for up to a day
		// (daily) or a week (weekly). The report audience and the
		// alert audience are not the same people: the recipients go to
		// the handler, the failures go to ALERT_RECIPIENTS.
		{
			Name:     worklogsDailyTaskName,
			Schedule: worklogsDailySchedule,
			Handler: worklogsreport.SendDaily(worklogReportClient, worklogsDailyEmail,
				periodStart(worklogsDailySchedule),
				worklogsDailyTo, worklogsDailyCc, worklogRecipientSource,
				worklogCaseLinkBase, alertsEnabled),
			// --from-date/--to-date/--recipients/--cc of a manual run-now only; the
			// scheduled handler above is untouched. See worklogsRunNow.
			RunNowNarrow: worklogsRunNow(worklogreport.CadenceDaily, worklogsDailyEmail, emailClient,
				func(email notify.Sender, win worklogsreport.Override, rec []string) func(ctx context.Context) error {
					return worklogsreport.SendDailyWith(worklogReportClient, email,
						periodStart(worklogsDailySchedule),
						orRecipients(worklogsDailyTo, rec), worklogsDailyCc, worklogRecipientSource,
						worklogCaseLinkBase, alertsEnabled, win)
				}),
			RunNowFlags: worklogsRunNowFlags,
		},
		{
			Name:     worklogsWeeklyTaskName,
			Schedule: worklogsWeeklySchedule,
			Handler: worklogsreport.SendWeekly(worklogReportClient, worklogsWeeklyEmail,
				periodStart(worklogsWeeklySchedule),
				worklogsWeeklyTo, worklogsWeeklyCc, worklogRecipientSource,
				worklogCaseLinkBase, alertsEnabled),
			// --from-date/--to-date/--recipients/--cc of a manual run-now only; the
			// scheduled handler above is untouched. See worklogsRunNow.
			RunNowNarrow: worklogsRunNow(worklogreport.CadenceWeekly, worklogsWeeklyEmail, emailClient,
				func(email notify.Sender, win worklogsreport.Override, rec []string) func(ctx context.Context) error {
					return worklogsreport.SendWeeklyWith(worklogReportClient, email,
						periodStart(worklogsWeeklySchedule),
						orRecipients(worklogsWeeklyTo, rec), worklogsWeeklyCc, worklogRecipientSource,
						worklogCaseLinkBase, alertsEnabled, win)
				}),
			RunNowFlags: worklogsRunNowFlags,
		},
		// Query-hour utilisation, ported from ServiceNow's two flows.
		//
		// The weekly report's audience is DERIVED from the accounts it
		// reports on, so To and Cc are left nil here: the failure
		// alerts go to ALERT_RECIPIENTS, and the report goes to the
		// owners of whichever accounts are breaching that week.
		//
		// The notification task also RECOMPUTES, which is what makes
		// the crossings detectable at all -- it compares the state it
		// derives against the one already stored. Scheduled hourly so
		// a breach is noticed the same day rather than at the weekly.
		{
			Name:     queryHoursNoticeTaskName,
			Schedule: scheduleFor(scheduleOverrides, queryHoursNoticeTaskName, "15 * * * *"),
			Handler: queryhoursreport.SendUsageNotifications(queryHourClient, queryHoursNoticeEmail,
				queryHoursNoticeCc, queryHoursOverride, alertsEnabled),
			// --recipients/--cc of a manual run-now only; see reportRunNow. A
			// transition whose owners are unknown is still skipped.
			RunNowFlags: reportRunNowFlags,
			RunNowNarrow: consumesCrossings(reportRunNow(queryHoursNoticeEmail, emailClient,
				func(email notify.Sender, _ []string) func(ctx context.Context) error {
					return queryhoursreport.SendUsageNotifications(queryHourClient, email,
						queryHoursNoticeCc, queryHoursOverride, alertsEnabled)
				})),
		},
		{
			Name:     queryHoursWeeklyTaskName,
			Schedule: scheduleFor(scheduleOverrides, queryHoursWeeklyTaskName, "0 4 * * 1"),
			Handler: queryhoursreport.SendWeeklyReport(queryHourClient, queryHoursWeeklyEmail,
				queryHoursWeeklyTo, queryHoursWeeklyCc, queryHoursOverride, alertsEnabled),
			// --recipients/--cc of a manual run-now only; see reportRunNow.
			RunNowFlags: reportRunNowFlags,
			RunNowNarrow: reportRunNow(queryHoursWeeklyEmail, emailClient,
				func(email notify.Sender, rec []string) func(ctx context.Context) error {
					return queryhoursreport.SendWeeklyReport(queryHourClient, email,
						orRecipients(queryHoursWeeklyTo, rec), queryHoursWeeklyCc, queryHoursOverride, alertsEnabled)
				}),
		},
		// The first sub-cron here that does real, per-row, multi-step,
		// partial-failure-tolerant work rather than a bulk delete or a
		// read-only report — see internal/announcementpublish's own doc
		// comments for the full design. Default schedule is tight (every 15
		// minutes) so it's ready the moment this component's own Choreo
		// Scheduled Task trigger cadence is tightened to match — actual
		// publish promptness is bounded by that shared trigger frequency,
		// not by this schedule string alone (see this component's own
		// CLAUDE.md, "The core mechanism").
		{
			Name:     publishScheduledAnnouncementsTaskName,
			Schedule: scheduleFor(scheduleOverrides, publishScheduledAnnouncementsTaskName, "*/15 * * * *"),
			Handler:  announcementpublish.PublishDue(announcementPublishClient),
			To:       publishScheduledAnnouncementsTo,
			Cc:       publishScheduledAnnouncementsCc,
		},
		// The monthly time card report; see timeCardProjectKeys above. Default
		// schedule is 05:30 UTC on the 2nd (override via SUB_CRON_SCHEDULES). The
		// reported month is the one before the PERIOD KEY's month, so every retry
		// of a period reports the same month.
		//
		// MaxAttempts is 2 for the reason acp_closure's is: the handler has no
		// memory of what it mailed, so a retry after a partial failure mails the
		// projects that had succeeded again. One retry is the compromise between
		// that and a transient entity-service outage losing the month's report;
		// the failure alert says when no retry is coming, and
		// --run-now=time_card_report --project-key=<KEY> re-sends one project.
		{
			Name:     timecardreport.TaskName,
			Schedule: timeCardSchedule,
			Handler: timecardreport.SendReports(timeCardsClient, timeCardEmail, periodStart(timeCardSchedule),
				timecardreport.Config{ProjectKeys: timeCardProjectKeys}, alertsEnabled),
			To:          timeCardTo,
			Cc:          timeCardCc,
			MaxAttempts: 2,
			// --project-key/--to/--cc of a manual run-now only. These can widen a
			// run; see registry.Task.RunNowNarrow and timeCardRunNow.
			RunNowFlags: timeCardRunNowFlags,
			RunNowNarrow: timeCardRunNow(timeCardEmail, emailClient, timeCardProjectKeys,
				func(email notify.Sender, cfg timecardreport.Config) func(ctx context.Context) error {
					return timecardreport.SendReports(timeCardsClient, email, periodStart(timeCardSchedule), cfg, alertsEnabled)
				}),
		},
		deprecatedUsageTask,
		// The two outage emails (internal-stakeholder notification and SRE
		// outage communication) used to be sub-crons here. They moved to
		// entity-service's outage notice drainer and csm-notification-service,
		// which send them seconds after the change rather than on this tick.
	}
	tasks = append(tasks, regressionTasks...)
	tasks = append(tasks, eolUsageTask, amUsageTask)

	// Removes the files of work items closed for a long time (see above). Daily at
	// 04:00, after the upload cleanup.
	if attachmentRetentionEnabled {
		// A tryout runs against the real entity-service outside the ledger, so it is
		// always a dry run and can never remove a customer's file.
		if strings.TrimSpace(os.Getenv("TRYOUT_TASK")) == attachmentRetentionTaskName && !attachmentRetentionCfg.DryRun {
			slog.Warn("TRYOUT_TASK is attachment_retention_expire: running as a dry run, nothing will be removed; set ATTACHMENT_RETENTION_DRY_RUN=true explicitly to silence this")
			attachmentRetentionCfg.DryRun = true
		}
		tasks = append(tasks, registry.Task{
			Name:     attachmentRetentionTaskName,
			Schedule: scheduleFor(scheduleOverrides, attachmentRetentionTaskName, "0 4 * * *"),
			Handler:  housekeeping.ExpireClosedAttachments(ledgerClient, attachmentRetentionCfg),
			To:       attachmentRetentionTo,
			Cc:       attachmentRetentionCc,
		})
	}

	// Registered only when enabled, rather than registered-and-inert, so the
	// ledger shows no run at all for a task that is switched off -- an inert
	// task recording successful no-op runs every tick would read, months from
	// now, as evidence the port was working.
	//
	// Every 5 minutes: this is the only task whose output is public and
	// time-critical, and its real promptness is bounded by this component's
	// Choreo trigger cadence anyway (see CLAUDE.md, "The core mechanism").
	if cloudStatusEnabled {
		tasks = append(tasks, registry.Task{
			Name:     cloudStatusTaskName,
			Schedule: scheduleFor(scheduleOverrides, cloudStatusTaskName, "*/5 * * * *"),
			Handler:  cloudstatus.DeliverDue(cloudStatusClient, cloudStatusWebhook),
			To:       cloudStatusTo,
			Cc:       cloudStatusCc,
		})
	}

	// Recomputes every committed service offering's uptime and rewrites
	// service_availability -- the Go port of ServiceNow's "Calculate
	// Availability" job, which has run nightly since 2022 and whose
	// 212,904 rows the Cloud Status Dashboard reads on every page load.
	//
	// *** THIS IS THE PRODUCER FOR THREE ALREADY-PORTED ENDPOINTS. ***
	// /cloud-status/monitors, /availabilities and /availability-history
	// all read that table, and nothing in Postgres has ever written it:
	// csm-sync-service mirrors ServiceNow's output. At cutover the
	// dashboard's figures would simply stop advancing, with no error
	// anywhere, because reading a table nobody updates looks exactly
	// like reading a table where nothing happened.
	//
	// *** 03:00 UTC, NOT 10:00. *** ServiceNow fires at 10:00 UTC and
	// computes the PREVIOUS day under the legacy engine. v2 computes
	// TODAY, continuously, so the hour no longer carries that meaning
	// and the only thing it needs to be is quiet. 03:00 UTC is 08:30 in
	// Asia/Colombo -- before the working day, after the overnight
	// batch window.
	//
	// Registering this is a paired change with disabling ServiceNow's
	// "Calculate Availability" job: two writers on one table, keyed
	// differently, would double every subject's rows. Hence
	// AVAILABILITY_RECALC_ENABLED, default false (see the client above).
	if availabilityEnabled {
		tasks = append(tasks, registry.Task{
			Name:     availabilityTaskName,
			Schedule: scheduleFor(scheduleOverrides, availabilityTaskName, "0 3 * * *"),
			Handler:  availability.RecalculateAvailability(availabilityClient),
			To:       availabilityTo,
			Cc:       availabilityCc,
		})
	}

	// The audit log's weekly upkeep: creates the coming monthly partitions, checks
	// the log's health and puts back missing audit triggers, all inside entity-service.
	// Mondays at 01:00 UTC. It is safe to repeat, so a failed run is simply tried again.
	// It fails, and so is mailed, when it found a health problem, repaired a trigger
	// (its history had a gap) or could not repair one.
	if auditLogMaintenanceEnabled {
		tasks = append(tasks, registry.Task{
			Name:     auditLogMaintenanceTaskName,
			Schedule: scheduleFor(scheduleOverrides, auditLogMaintenanceTaskName, "0 1 * * 1"),
			Handler:  auditlog.Maintenance(auditLogClient),
			To:       auditLogMaintenanceTo,
			Cc:       auditLogMaintenanceCc,
		})
	}

	// Rebuilds the daily and monthly usage rows from the hourly and daily ones --
	// the Go replacement for ServiceNow's UsageAggregator. The arithmetic is
	// set-based SQL in entity-service (migration 0245); these tasks only trigger it.
	//
	// *** OFF UNLESS USAGE_ROLLUP_ENABLED=true. *** ServiceNow's aggregation jobs
	// keep writing u_daily_usage_summary and u_monthly_usage_count, which
	// csm-sync-service mirrors into the same Postgres tables, so two writers would
	// fight over those rows (and csm-sync's delete_sync would remove rows
	// ServiceNow does not have). Turn it on in the same change that switches the
	// ServiceNow jobs and those csm-sync jobs off.
	//
	// Daily at 00:30 UTC rebuilds the last USAGE_ROLLUP_DAILY_LOOKBACK_DAYS days
	// (default 2) before today; ingestion keeps today's rows current by itself.
	// Monthly at 01:30 UTC rebuilds last month and the current one. Both are
	// idempotent, so a repeated or missed run is safe. Each handler's clock is its
	// scheduled period's start, not the wall clock: a failed run retried after
	// midnight (or a month boundary) still rebuilds the days (or months) it was for.
	if usageRollupEnabled {
		usageRollupLookbackDays := int(envDays("USAGE_ROLLUP_DAILY_LOOKBACK_DAYS", 2).Hours() / 24)
		usageRollupDailySchedule := scheduleFor(scheduleOverrides, usageRollupDailyTaskName, "30 0 * * *")
		usageRollupMonthlySchedule := scheduleFor(scheduleOverrides, usageRollupMonthlyTaskName, "30 1 * * *")
		tasks = append(tasks,
			registry.Task{
				Name:     usageRollupDailyTaskName,
				Schedule: usageRollupDailySchedule,
				Handler:  usagerollup.DailyRollup(usageRollupClient, usageRollupLookbackDays, periodStart(usageRollupDailySchedule)),
				To:       usageRollupDailyTo,
				Cc:       usageRollupDailyCc,
			},
			registry.Task{
				Name:     usageRollupMonthlyTaskName,
				Schedule: usageRollupMonthlySchedule,
				Handler:  usagerollup.MonthlyRollup(usageRollupClient, periodStart(usageRollupMonthlySchedule)),
				To:       usageRollupMonthlyTo,
				Cc:       usageRollupMonthlyCc,
			},
		)
	}

	// PLG signups from Moesif, every 15 minutes by default. A run reads a
	// window of at least two driver intervals (and 2 hours), so a missed or
	// failed run is covered by the next; ingest is idempotent, so the overlap
	// is harmless. The handler reads the wall clock, not the period start: the
	// window must end now to catch the newest signups.
	if !plgMoesifSyncEnabled && envBool("PLG_MOESIF_SYNC_ACTIVATION_ENABLED", false) {
		slog.Warn("PLG_MOESIF_SYNC_ACTIVATION_ENABLED has no effect: plg_product_activation also needs PLG_MOESIF_SYNC_ENABLED=true")
	}
	if plgMoesifSyncEnabled {
		window := max(2*driverInterval, 2*time.Hour)
		if minutes := envInt("PLG_MOESIF_SYNC_WINDOW_MINUTES", 0); minutes > 0 {
			window = time.Duration(minutes) * time.Minute
		}
		// There is no cursor: a window shorter than the longest time between two
		// runs (the schedule's gap, plus up to one driver interval of delay) loses events.
		plgMoesifSyncSchedule := scheduleFor(scheduleOverrides, plgMoesifSyncTaskName, "*/15 * * * *")
		gap, err := schedule.LongestGap(plgMoesifSyncSchedule, time.Now().UTC())
		if err != nil {
			slog.Error("plg moesif sync: invalid schedule", "err", err)
			os.Exit(1)
		}
		if window < gap+driverInterval {
			slog.Error("PLG_MOESIF_SYNC_WINDOW_MINUTES is shorter than the time between runs; events would be missed",
				"window", window, "needed", gap+driverInterval)
			os.Exit(1)
		}
		events := splitComma(os.Getenv("PLG_MOESIF_SYNC_EVENTS"))
		if len(events) == 0 {
			events = plgsignups.DefaultEvents
		}
		productFields := splitComma(os.Getenv("PLG_MOESIF_SYNC_PRODUCT_FIELDS"))
		if len(productFields) == 0 {
			productFields = plgsignups.DefaultProductFields
		}
		tasks = append(tasks, registry.Task{
			Name:     plgMoesifSyncTaskName,
			Schedule: plgMoesifSyncSchedule,
			Handler: plgsignups.Sync(moesifClient, plgSignupsClient, plgsignups.Options{
				Events:         events,
				ProductFields:  productFields,
				MetadataPrefix: os.Getenv("PLG_MOESIF_SYNC_METADATA_PREFIX"),
				Window:         window,
				BatchSize:      plgCfg.SyncBatchSize,
				MaxPages:       plgCfg.SyncMaxPages,
			}, time.Now),
			To: plgMoesifSyncTo,
			Cc: plgMoesifSyncCc,
		})

		// Optional, off by default: add a product to an organisation the first time its
		// console is opened. Its own task and schedule (weekly by default): the read looks
		// back over the whole trial, so it does not need the sync's 15 minutes.
		if envBool("PLG_MOESIF_SYNC_ACTIVATION_ENABLED", false) {
			events := splitComma(os.Getenv("PLG_MOESIF_SYNC_ACTIVATION_EVENTS"))
			if len(events) == 0 {
				events = plgsignups.DefaultActivationEvents
			}
			platformProducts := plgsignups.DefaultPlatformProducts
			if raw := os.Getenv("PLG_MOESIF_SYNC_PLATFORM_PRODUCTS"); strings.TrimSpace(raw) != "" {
				var perr error
				if platformProducts, perr = plgsignups.ParsePlatformProducts(raw); perr != nil {
					slog.Error("invalid PLG_MOESIF_SYNC_PLATFORM_PRODUCTS", "err", perr)
					os.Exit(1)
				}
			}
			var backfillFrom time.Time
			if raw := strings.TrimSpace(os.Getenv("PLG_MOESIF_SYNC_ACTIVATION_BACKFILL_FROM")); raw != "" {
				var perr error
				if backfillFrom, perr = time.Parse("2006-01-02", raw); perr != nil {
					slog.Error("PLG_MOESIF_SYNC_ACTIVATION_BACKFILL_FROM must be a date, YYYY-MM-DD", "err", perr)
					os.Exit(1)
				}
				slog.Warn("PLG_MOESIF_SYNC_ACTIVATION_BACKFILL_FROM is set: activation runs read back to that date; unset it once the backfill has run",
					"from", raw)
			}
			trialDays := envInt("PLG_MOESIF_SYNC_ACTIVATION_TRIAL_DAYS", 0)
			if trialDays <= 0 {
				trialDays = plgsignups.DefaultActivationTrialDays
			}
			activationSchedule := scheduleFor(scheduleOverrides, plgActivationTaskName, plgsignups.DefaultActivationSchedule)
			// There is no cursor: the read looks back over the trial, which must cover the time
			// between two runs (plus up to one driver interval of delay), or activations are lost.
			agap, err := schedule.LongestGap(activationSchedule, time.Now().UTC())
			if err != nil {
				slog.Error("plg product activation: invalid schedule", "err", err)
				os.Exit(1)
			}
			if lookBack := time.Duration(trialDays) * 24 * time.Hour; lookBack < agap+driverInterval {
				slog.Error("PLG_MOESIF_SYNC_ACTIVATION_TRIAL_DAYS is shorter than the time between activation runs; activations would be missed",
					"lookBack", lookBack, "needed", agap+driverInterval)
				os.Exit(1)
			}
			tasks = append(tasks, registry.Task{
				Name:     plgActivationTaskName,
				Schedule: activationSchedule,
				Handler: plgsignups.Activate(moesifClient, plgSignupsClient, plgsignups.ActivationOptions{
					Events:           events,
					PlatformProducts: platformProducts,
					TrialDays:        trialDays,
					BackfillFrom:     backfillFrom,
					MaxOrganisations: envInt("PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS", 0),
					BatchSize:        plgCfg.SyncBatchSize,
				}, time.Now),
				To: plgActivationTo,
				Cc: plgActivationCc,
			})
		}
	}

	// Registration playbooks filled from Moesif activity, hourly, after the
	// signups sync. A dry run (the default) derives and logs, writes nothing.
	if plgValidationEnabled {
		tasks = append(tasks, registry.Task{
			Name:     plgValidationTaskName,
			Schedule: scheduleFor(scheduleOverrides, plgValidationTaskName, "20 * * * *"),
			Handler: plgvalidation.Run(moesifClient, plgValidationClient, plgvalidation.Options{
				Products: plgCfg.Products,
				Window:   time.Duration(plgCfg.WindowHours) * time.Hour,
				Thresholds: plgvalidation.Thresholds{
					Eligible: plgCfg.Eligible,
					Moderate: plgCfg.Moderate,
				},
				Grace:             time.Duration(plgCfg.GraceHours) * time.Hour,
				DryRun:            envBool("PLG_REGISTRATION_VALIDATION_DRY_RUN", true),
				MaxPages:          plgCfg.MaxPages,
				ClassifyMaxPerRun: plgCfg.ClassifyMaxPerRun,
				// Typed nils would make the interfaces non-nil.
				Directory:  directoryOrNil(plgDirectory),
				Classifier: classifierOrNil(plgClassifier),
			}, time.Now),
			To: plgValidationTo,
			Cc: plgValidationCc,
		})
	}

	// WSO2 Cloud orgs' monthly active users from Moesif, daily: the current
	// month so far and the previous month. A dry run (the default) counts and
	// logs the totals, and stores nothing.
	if cloudMAUEnabled {
		var excluded []string
		if v, ok := os.LookupEnv("WSO2_CLOUD_MAU_EXCLUDED_ACTIONS"); ok {
			excluded = splitComma(v) // set but empty: every action counts
			if excluded == nil {
				excluded = []string{}
			}
		}
		tasks = append(tasks, registry.Task{
			Name:     cloudMAUTaskName,
			Schedule: scheduleFor(scheduleOverrides, cloudMAUTaskName, "0 2 * * *"),
			Handler: cloudmau.Run(cloudMAUMoesif, cloudMAUClient, cloudmau.Options{
				ExcludedActions: excluded,
				MaxOrgs:         envInt("WSO2_CLOUD_MAU_MAX_ORGS", 10000),
				Partitions:      envInt("WSO2_CLOUD_MAU_PARTITIONS", 1),
				DryRun:          envBool("WSO2_CLOUD_MAU_DRY_RUN", true),
			}, time.Now),
			To: cloudMAUTo,
			Cc: cloudMAUCc,
		})
	}

	// The rota reminder tasks, on the days and times the rota's owners
	// asked for, all at 03:30 UTC = 09:00 Colombo (Colombo has no DST;
	// TZ=UTC-dependent like every schedule here, see
	// internal/schedule.PeriodKey):
	//   - rota_weekday_reminder, Sun-Thu: the next working day's windows, the
	//     day before each (Sunday announces Monday), one email each with its
	//     calendar invitation;
	//   - rota_monday_reminder, Fri: the coming Monday's windows again, an
	//     advance notice before the weekend on top of Sunday's (same
	//     invitations, so Sunday's arrive as updates);
	//   - rota_weekend_notice, Mon-Thu: once the coming weekend is fully
	//     marked, its summary and one invitation per team per day, sent once
	//     (on Monday when it is already marked); until then the rota admins
	//     are asked every morning;
	//   - rota_weekend_reminder, Fri: the weekend summary again, the
	//     invitations as updates, and cancellations;
	//   - rota_weekday_mark_check, Sat-Wed at 17:00 Colombo (scheduled
	//     below): the evening before each weekday reminder, tells the rota
	//     admins about a weekday rotation that is short of people.
	// A task's SUB_CRON_RECIPIENTS to/cc get its failure alerts; they are
	// copied on its emails only with ROTA_REMINDER_COPY_TASK_RECIPIENTS=true.
	if rotaRemindersAvailable {
		family := envString("ROTA_REMINDER_FAMILY", "CRE")
		copyTaskRecipients := envBool("ROTA_REMINDER_COPY_TASK_RECIPIENTS", false)
		// Invitations need an organizer: the address the emails come from,
		// without the display name a "Name <address>" sender carries.
		organizer, organizerOK := rotareminder.InviteOrganizer(os.Getenv("EMAIL_FROM_ADDRESS"))
		invites := envBool("ROTA_REMINDER_INVITES_ENABLED", true)
		if invites && !organizerOK {
			slog.Warn("rota reminder calendar invitations are off: EMAIL_FROM_ADDRESS is not set or holds no email address, and an invitation needs an organizer")
			invites = false
		}
		scheduleURL := strings.TrimSpace(os.Getenv("ROTA_REMINDER_SCHEDULE_URL"))
		if scheduleURL != "" && !rotareminder.ValidScheduleURL(scheduleURL) {
			slog.Warn("ROTA_REMINDER_SCHEDULE_URL is not an http(s) URL; the rota reminders go without the Team Schedule link")
			scheduleURL = ""
		}
		weekendRequired := parseRequired("ROTA_REMINDER_WEEKEND_REQUIRED",
			envString("ROTA_REMINDER_WEEKEND_REQUIRED", "CRE_WEEKEND=3,CRE_WEEKEND_NIGHT=1"))
		// How many people each weekday rotation needs, checked by
		// rota_weekday_mark_check the evening before the reminders.
		weekdayRequired := parseRequired("ROTA_REMINDER_WEEKDAY_REQUIRED",
			envString("ROTA_REMINDER_WEEKDAY_REQUIRED", "CRE_EVENING=7"))
		// Each task's config carries its schedule's period (the run's rota
		// days are counted from it, so a retry announces what the scheduled
		// run would have) and the engine's failure audience for it (a run in
		// which only some emails failed reports them itself; see
		// rotareminder.Config.AlertTo).
		// A rotation worked on another clock keeps its hours there: the
		// Americas Weekend is 08:00-18:00 in Los Angeles, whatever span of
		// IST that is.
		rotaWindows, err := rotareminder.ParseWindows(envString("ROTA_REMINDER_WINDOWS", "CRE_WEEKEND_NIGHT=08:00-18:00 America/Los_Angeles,CRE_WEEKEND_NIGHT_OC=08:00-18:00 America/Los_Angeles"))
		if err != nil {
			slog.Error("ROTA_REMINDER_WINDOWS is malformed; refusing to start", "err", err)
			os.Exit(1)
		}
		// The CRE weekend summary also lists the SRE people on the weekend
		// (SaaS weekend day and TZ3 night), for information.
		var rotaSupport rotareminder.SupportRota
		if strings.EqualFold(family, "CRE") {
			rotaSupport = rotareminder.SREWeekendSupport()
		}
		rotaConfig := func(task, sched string, rotations map[string]string, to, cc []string) rotareminder.Config {
			var copied []string
			if copyTaskRecipients {
				copied = append(append(copied, to...), cc...)
			}
			cfg := rotareminder.Config{
				Family:          family,
				Rotations:       rotations,
				Copy:            copied,
				RedirectTo:      splitComma(os.Getenv("ROTA_REMINDER_REDIRECT_TO")),
				ScheduleURL:     scheduleURL,
				Invites:         invites,
				OrganizerEmail:  organizer,
				Required:        weekendRequired,
				WeekdayRequired: weekdayRequired,
				Support:         rotaSupport,
				Windows:         rotaWindows,
				Settings:        teamScheduleClient,
				EmailsEnabled:   alertsEnabled,
				Zone:            rotaZone,
				Now:             time.Now,
				Anchor:          periodStart(sched),
				Task:            task,
				AlertTo:         append(append([]string{}, to...), alertRecipients...),
				AlertCc:         cc,
			}
			// The rota handlers get the raw email client, so a tryout of one
			// runs as "Send a test to me" aimed at its debug list: every email,
			// alerts included, goes there marked [Test], invitations carry test
			// event ids, and the weekend send record is neither read nor
			// written, so the real reminders still go out afterwards.
			if isTryoutOf(task, os.Getenv("TRYOUT_TASK")) {
				cfg = rotareminder.AsTryout(cfg, debugFor(recipientOverrides, task))
			}
			return cfg
		}
		weekdayRotations := parseRotations("ROTA_REMINDER_WEEKDAY_SHIFTS",
			envString("ROTA_REMINDER_WEEKDAY_SHIFTS", "CRE_MORNING=Morning,CRE_MORNING_OC=On-call,CRE_EVENING=Evening"))
		weekendRotations := parseRotations("ROTA_REMINDER_WEEKEND_SHIFTS",
			envString("ROTA_REMINDER_WEEKEND_SHIFTS", "CRE_WEEKEND=LK Weekend,CRE_WEEKEND_NIGHT=Americas Weekend,CRE_WEEKEND_NIGHT_OC=Americas On-call"))
		rotaWeekdaySchedule := scheduleFor(scheduleOverrides, rotaWeekdayTaskName, "30 3 * * 0-4")
		rotaMondaySchedule := scheduleFor(scheduleOverrides, rotaMondayTaskName, "30 3 * * 5")
		rotaWeekendSchedule := scheduleFor(scheduleOverrides, rotaWeekendTaskName, "30 3 * * 1-4")
		rotaWeekendReminderSchedule := scheduleFor(scheduleOverrides, rotaWeekendReminderTaskName, "30 3 * * 5")
		// "Send now" requests are picked up at every run: the schedule is finer
		// than the driver, so it is due at each tick.
		rotaManualSchedule := scheduleFor(scheduleOverrides, rotaManualTaskName, "*/5 * * * *")
		// 11:30 UTC = 17:00 Colombo, Saturday to Wednesday: the evening before
		// each rota_weekday_reminder run (Sun-Thu), so the rota admins hear of
		// an incomplete weekday rota with a working evening to fix it.
		rotaMarkCheckSchedule := scheduleFor(scheduleOverrides, rotaMarkCheckTaskName, "30 11 * * 0-3,6")
		// The weekday reminders, scheduled (Monday's Friday one included) and
		// "Send now", copy the rota admins.
		withAdmins := func(cfg rotareminder.Config) rotareminder.Config {
			cfg.Admins = teamScheduleClient
			return cfg
		}
		tasks = append(tasks,
			registry.Task{
				Name:     rotaWeekdayTaskName,
				Schedule: rotaWeekdaySchedule,
				Handler: rotareminder.WeekdayReminder(teamScheduleClient, emailClient,
					withAdmins(rotaConfig(rotaWeekdayTaskName, rotaWeekdaySchedule, weekdayRotations, rotaWeekdayTo, rotaWeekdayCc))),
				To: rotaWeekdayTo,
				Cc: rotaWeekdayCc,
			},
			registry.Task{
				Name:     rotaMondayTaskName,
				Schedule: rotaMondaySchedule,
				Handler: rotareminder.MondayReminder(teamScheduleClient, emailClient,
					withAdmins(rotaConfig(rotaMondayTaskName, rotaMondaySchedule, weekdayRotations, rotaMondayTo, rotaMondayCc))),
				To: rotaMondayTo,
				Cc: rotaMondayCc,
			},
			registry.Task{
				Name:     rotaMarkCheckTaskName,
				Schedule: rotaMarkCheckSchedule,
				Handler: rotareminder.WeekdayMarkCheck(teamScheduleClient, teamScheduleClient, emailClient,
					rotaConfig(rotaMarkCheckTaskName, rotaMarkCheckSchedule, weekdayRotations, rotaMarkCheckTo, rotaMarkCheckCc)),
				To: rotaMarkCheckTo,
				Cc: rotaMarkCheckCc,
			},
			registry.Task{
				Name:     rotaWeekendTaskName,
				Schedule: rotaWeekendSchedule,
				Handler: rotareminder.WeekendNotice(teamScheduleClient, teamScheduleClient, emailClient,
					rotaConfig(rotaWeekendTaskName, rotaWeekendSchedule, weekendRotations, rotaWeekendTo, rotaWeekendCc)),
				To: rotaWeekendTo,
				Cc: rotaWeekendCc,
			},
			registry.Task{
				Name:     rotaWeekendReminderTaskName,
				Schedule: rotaWeekendReminderSchedule,
				Handler: rotareminder.WeekendReminder(teamScheduleClient, teamScheduleClient, emailClient,
					rotaConfig(rotaWeekendReminderTaskName, rotaWeekendReminderSchedule, weekendRotations, rotaWeekendReminderTo, rotaWeekendReminderCc)),
				To: rotaWeekendReminderTo,
				Cc: rotaWeekendReminderCc,
			},
			registry.Task{
				Name:     rotaManualTaskName,
				Schedule: rotaManualSchedule,
				Handler: rotareminder.ManualReminder(teamScheduleClient, teamScheduleClient, teamScheduleClient, emailClient,
					withAdmins(rotaConfig(rotaManualTaskName, rotaManualSchedule, weekdayRotations, rotaManualTo, rotaManualCc)),
					rotaConfig(rotaManualTaskName, rotaManualSchedule, weekendRotations, rotaManualTo, rotaManualCc)),
				To: rotaManualTo,
				Cc: rotaManualCc,
			},
		)

		// Working on a public holiday (CRE): 09:00 Colombo on weekdays, each
		// CRE team's leads and rota managers are reminded to mark who works
		// on a coming public holiday -- 14 days before, then 7 days, 2 and 1
		// working days before while the team is not fully marked. Which
		// reminders are due is entity-service's decision; each is recorded
		// there, so it goes once. Every reminder day is a weekday (a weekend
		// holiday gets no tag), so the task runs Monday to Friday.
		holidayReminderSchedule := scheduleFor(scheduleOverrides, holidayReminderTaskName, "30 3 * * 1-5")
		// A tryout sends to the task's debug list and records no stage, so
		// the leads still get that reminder when it is next due.
		holidayRedirect := splitComma(os.Getenv("ROTA_REMINDER_REDIRECT_TO"))
		holidayTryout := isTryoutOf(holidayReminderTaskName, os.Getenv("TRYOUT_TASK"))
		if holidayTryout {
			holidayRedirect = debugFor(recipientOverrides, holidayReminderTaskName)
		}
		tasks = append(tasks, registry.Task{
			Name:     holidayReminderTaskName,
			Schedule: holidayReminderSchedule,
			Handler: holidayreminder.Run(teamScheduleClient, emailClient, holidayreminder.Config{
				ScheduleURL:   scheduleURL,
				RedirectTo:    holidayRedirect,
				EmailsEnabled: alertsEnabled,
				Zone:          rotaZone,
				Anchor:        periodStart(holidayReminderSchedule),
				Tryout:        holidayTryout,
			}),
			To: holidayReminderTo,
			Cc: holidayReminderCc,
		})
	}

	// Daily at 02:30 UTC (08:00 IST), every day including weekends, the slot the
	// legacy job this replaces ran in (TZ=UTC-dependent, like every schedule
	// here; the real firing is the first driver start after the slot). The limit is per UTC day and enforced by
	// entity-service from its audit table, so the engine retrying a failed run
	// the same day cannot exceed it. A partial failure is retried the next tick:
	// tickets already advanced are no longer due, so only what is left is done.
	if autoclosureEnabled {
		autoclosureCfg := autoclosure.RunConfig{
			IntervalDays: envInt("AUTOCLOSURE_INTERVAL_DAYS", 7),
			DailyLimit:   envInt("AUTOCLOSURE_DAILY_LIMIT", 500),
			// Solution Proposed on its own first, then Awaiting Info: set
			// AUTOCLOSURE_STATES=solution_proposed until the first has been watched.
			States:    splitComma(os.Getenv("AUTOCLOSURE_STATES")),
			Templates: autoclosureTemplates(),
			// AUTOCLOSURE_DRY_RUN=true: decide and log, change nothing. Use it to see
			// what the first real run would do to a large backlog.
			DryRun: envBool("AUTOCLOSURE_DRY_RUN", false),
		}
		// A value entity-service would reject on every call must stop startup, not
		// fail and alert every day while no ticket is processed.
		if err := autoclosureCfg.Validate(); err != nil {
			slog.Error("invalid AUTOCLOSURE_* configuration; refusing to start", "err", err)
			os.Exit(1)
		}
		// A tryout runs the handler once, outside the ledger, against the real
		// entity-service: here that would comment on and close real tickets. Only the
		// debug recipients are protected from the alert email, not the tickets, so a
		// tryout of this task is always a dry run.
		if strings.TrimSpace(os.Getenv("TRYOUT_TASK")) == autoclosureTaskName && !autoclosureCfg.DryRun {
			slog.Warn("TRYOUT_TASK is case_autoclosure: running as a dry run, nothing will be changed; set AUTOCLOSURE_DRY_RUN=true explicitly to silence this")
			autoclosureCfg.DryRun = true
		}
		// AUTOCLOSURE_SCHEDULED=false keeps the task configured but off the
		// schedule: it then runs only on demand (--run-now=case_autoclosure).
		// Anything but a boolean refuses to start, like the other AUTOCLOSURE_*
		// settings: a typo must not silently leave the schedule on or off.
		autoclosureScheduled, err := parseStrictBool("AUTOCLOSURE_SCHEDULED", os.Getenv("AUTOCLOSURE_SCHEDULED"), true)
		if err != nil {
			slog.Error("invalid AUTOCLOSURE_* configuration; refusing to start", "err", err)
			os.Exit(1)
		}
		if !autoclosureScheduled {
			autoclosureUnscheduled = true
			slog.Info("case_autoclosure is not scheduled (AUTOCLOSURE_SCHEDULED=false): it runs only with --run-now=case_autoclosure")
		}
		// An on-demand run (--run-now=case_autoclosure) uses the configured settings
		// narrowed by its arguments, and the same handler and entity-service calls
		// as the scheduled run. Like every run-now it does not touch the ledger: a
		// ledger row would either mark the day's period done (suppressing the
		// scheduled run) or be claimed alongside it. Idempotence is entity-service's:
		// each ticket's advance is a compare-and-set claim, and the daily limit comes
		// from its audit table, so a run-now beside a scheduled run cannot send
		// anything twice or exceed the day's budget.
		runNowNarrow := func(o registry.RunNowOptions) (func(ctx context.Context) error, []any, error) {
			runCfg, err := narrowAutoclosure(autoclosureCfg, o)
			if err != nil {
				return nil, nil, err
			}
			if err := runCfg.Validate(); err != nil {
				return nil, nil, err
			}
			return autoclosure.Run(autoclosureClient, runCfg),
				[]any{"dryRun", runCfg.DryRun, "dailyLimit", runCfg.DailyLimit, "states", describeStates(runCfg.States)}, nil
		}
		tasks = append(tasks, registry.Task{
			Name:         autoclosureTaskName,
			Schedule:     scheduleFor(scheduleOverrides, autoclosureTaskName, autoclosureDefaultSchedule),
			Handler:      autoclosure.Run(autoclosureClient, autoclosureCfg),
			RunNowNarrow: runNowNarrow,
			RunNowFlags:  []string{"--dry-run", "--limit", "--states"},
			To:           autoclosureTo,
			Cc:           autoclosureCc,
		})
	}

	// Hourly, at whatever minute the Choreo trigger fires. A failed run is retried the next tick: closed
	// incidents are no longer due, so only what is left is attempted.
	if incidentAutocloseEnabled {
		// A tryout runs against the real entity-service outside the ledger, so,
		// as for case_autoclosure, it is always a dry run.
		if strings.TrimSpace(os.Getenv("TRYOUT_TASK")) == incidentAutocloseTaskName && !incidentAutocloseCfg.DryRun {
			slog.Warn("TRYOUT_TASK is incident_autoclose: running as a dry run, nothing will be closed; set INCIDENT_AUTOCLOSE_DRY_RUN=true explicitly to silence this")
			incidentAutocloseCfg.DryRun = true
		}
		// INCIDENT_AUTOCLOSE_SCHEDULED=false keeps the task configured but off the
		// schedule: it then runs only on demand (--run-now=incident_autoclose).
		// Anything but a boolean refuses to start, like the other
		// INCIDENT_AUTOCLOSE_* settings.
		incidentAutocloseScheduled, err := parseStrictBool("INCIDENT_AUTOCLOSE_SCHEDULED", os.Getenv("INCIDENT_AUTOCLOSE_SCHEDULED"), true)
		if err != nil {
			slog.Error("invalid INCIDENT_AUTOCLOSE_* configuration; refusing to start", "err", err)
			os.Exit(1)
		}
		if !incidentAutocloseScheduled {
			incidentAutocloseUnscheduled = true
			slog.Info("incident_autoclose is not scheduled (INCIDENT_AUTOCLOSE_SCHEDULED=false): it runs only with --run-now=incident_autoclose")
		}
		// An on-demand run uses the configured settings narrowed by its arguments
		// and writes no ledger row, like every run-now. That is safe beside the
		// scheduled run: entity-service re-checks each incident under its row lock
		// and recomputes the daily budget from its own data on every call.
		incidentRunNowNarrow := func(o registry.RunNowOptions) (func(ctx context.Context) error, []any, error) {
			runCfg, err := narrowIncidentAutoclose(incidentAutocloseCfg, o)
			if err != nil {
				return nil, nil, err
			}
			return incidentautoclose.Run(incidentAutocloseClient, runCfg),
				[]any{"dryRun", runCfg.DryRun, "dailyLimit", runCfg.DailyLimit}, nil
		}
		tasks = append(tasks, registry.Task{
			Name:         incidentAutocloseTaskName,
			Schedule:     scheduleFor(scheduleOverrides, incidentAutocloseTaskName, "0 * * * *"),
			Handler:      incidentautoclose.Run(incidentAutocloseClient, incidentAutocloseCfg),
			RunNowNarrow: incidentRunNowNarrow,
			RunNowFlags:  []string{"--dry-run", "--limit"},
			To:           incidentAutocloseTo,
			Cc:           incidentAutocloseCc,
		})
	}
	// entity-service's daily ACP reopen check -- see internal/acp's
	// RunReopenCheck and this component's CLAUDE.md, "ACP reopen check". OFF
	// unless ACP_REOPEN_CHECK_ENABLED=true; it needs entity-service with
	// CSM_ACP_REOPEN_ENABLED=true (else POST /acp/reopen-check is a 404 and
	// the run fails and alerts). Whether anything is written is
	// entity-service's own dry run (CSM_ACP_REOPEN_DRY_RUN), not a setting here.
	// Registered before acp_closure on purpose: the engine runs the tasks due
	// in one tick in registration order, so when one tick covers both (the
	// driver late, or a restart after 04:00 UTC) a project is reopened before
	// acp_closure could send it a reminder.
	if envBool("ACP_REOPEN_CHECK_ENABLED", false) {
		tasks = append(tasks, acpReopenCheckTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret,
			entityServiceScopes, scheduleOverrides, recipientOverrides))
	}
	// The Account Closure Process -- see internal/acp's package doc and this
	// component's CLAUDE.md, "ACP closure". OFF unless ACP_ENABLED=true: it
	// emails customers and suspends their projects in CSM and Salesforce, so
	// it is never on by accident, and no ACP_* setting is read (or required)
	// while it is off.
	if envBool("ACP_ENABLED", false) {
		tasks = append(tasks, acpTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret,
			entityServiceScopes, emailClient, emailBaseURL, alertsEnabled, scheduleOverrides, recipientOverrides))
	}
	// Redelivery of failed GitHub webhook deliveries (minute 50, ten minutes before the
	// reconcile). OFF unless PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED=true. One short,
	// bounded call (at most 2 minutes), so it is registered before the long reconcile.
	if productDiscussionWebhookRedeliveryEnabled() {
		tasks = append(tasks, productDiscussionWebhookRedeliveryTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret,
			entityServiceScopes, scheduleOverrides, recipientOverrides, driverInterval))
	}

	// Daily SLA snapshot of open product discussions (23:55 IST), for the product-lead
	// dashboard's trends -- see this component's CLAUDE.md, "Product discussion SLA
	// snapshot". OFF unless PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED=true. One short, bounded call, so it is registered
	// before the long reconcile and a reconcile in the same tick cannot delay it.
	if productDiscussionSLASnapshotEnabled() {
		tasks = append(tasks, productDiscussionSLASnapshotTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret,
			entityServiceScopes, scheduleOverrides, recipientOverrides))
	}

	// entity-service's hourly reconciliation of linked product discussions with GitHub
	// (git internals) -- see internal/productdiscussions and this component's CLAUDE.md,
	// "Product discussion reconcile". OFF unless PRODUCT_DISCUSSION_RECONCILE_ENABLED=true; it
	// needs entity-service with GIT_INTERNALS_ENABLED=true (else the route is a 404
	// and the run logs it and succeeds, with no alert). A run can take most of an hour (it stops before
	// the next slot), so it is registered last, after the short, bounded redelivery and SLA snapshot tasks: it does not delay the other tasks of the
	// same tick, which run one after another. A run occupies the process until its
	// deadline, so tasks due in later ticks of the same hour wait when DRIVER_INTERVAL is
	// shorter than an hour.
	if productDiscussionReconcileEnabled() {
		tasks = append(tasks, productDiscussionReconcileTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret,
			entityServiceScopes, scheduleOverrides, recipientOverrides, driverInterval))
	}

	// The weekly excluded-projects report: every project whose automatic
	// closure exclusion flag is set, mailed to the ACP standing recipients
	// (ACP_STANDING_CC_RECIPIENTS) so they review the exclusions. OFF unless
	// ACP_EXCLUDED_PROJECTS_REPORT_ENABLED=true, and it needs an entity-service
	// whose project search has the suspensionProcessOverridden filter. It
	// stands alone: independent of ACP_ENABLED. Its recipients are the standing
	// list, filtered to @wso2.com unless ACP_ALLOW_NON_WSO2_RECIPIENTS=true, as
	// every ACP mail is; a SUB_CRON_RECIPIENTS "to" for the task replaces them.
	// registry.Task.To/Cc stay nil, as for the other reports: a failure alerts
	// ALERT_RECIPIENTS alone.
	var acpExcludedRecipientTasks []string
	acpExcludedEnabled := envBool("ACP_EXCLUDED_PROJECTS_REPORT_ENABLED", false)
	if acpExcludedEnabled {
		task, hasRecipients := acpExcludedProjectsReportTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret,
			entityServiceScopes, emailClient, alertsEnabled, worklogCaseLinkBase, scheduleOverrides, recipientOverrides)
		tasks = append(tasks, task)
		if hasRecipients {
			acpExcludedRecipientTasks = append(acpExcludedRecipientTasks, acpexcludedscan.TaskName)
		}
	}

	// The weekly PLG overview: the Overview's charts for the last week and a table of the corporate,
	// eligible registrations in it, mailed to the task's own SUB_CRON_RECIPIENTS entry. OFF unless
	// PLG_OVERVIEW_REPORT_ENABLED=true. registry.Task.To/Cc stay nil, as for the other reports.
	var plgOverviewRecipientTasks []string
	plgOverviewEnabled := envBool("PLG_OVERVIEW_REPORT_ENABLED", false)
	if plgOverviewEnabled {
		task, hasRecipients := plgOverviewReportTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret,
			entityServiceScopes, emailClient, alertsEnabled, scheduleOverrides, recipientOverrides)
		tasks = append(tasks, task)
		if hasRecipients {
			plgOverviewRecipientTasks = append(plgOverviewRecipientTasks, plgoverview.TaskName)
		}
	}

	var tasksWithRecipients []string
	for _, t := range tasks {
		if !gronx.IsValid(t.Schedule) {
			slog.Error("invalid cron schedule for registered task; refusing to start", "task", t.Name, "schedule", t.Schedule)
			os.Exit(1)
		}
		if len(t.To) > 0 {
			tasksWithRecipients = append(tasksWithRecipients, t.Name)
		}
	}

	// A non-empty audience with no EMAIL_BASE_URL configured would otherwise
	// only surface the first time some task actually fails and tries to
	// send, as an opaque "invalid URL" error from a relative "/send-email"
	// path — much easier to catch here, at startup. Checked after tasks is
	// built so a per-task SUB_CRON_RECIPIENTS "to" list is covered too, not
	// just the standing ALERT_RECIPIENTS audience. Skipped entirely when
	// ALERTS_ENABLED=false — no email will ever be sent in that case, so an
	// unset EMAIL_BASE_URL isn't a misconfiguration.
	// The product regression reports and the EOL product usage report keep
	// their audience out of task.To (see their registration above), so it is
	// checked here by name instead.
	reportTasksWithOwnRecipients := append(append([]string{}, regressionTasksWithRecipients...), eolUsageTaskWithRecipients...)
	reportTasksWithOwnRecipients = append(reportTasksWithOwnRecipients, acpExcludedRecipientTasks...)
	reportTasksWithOwnRecipients = append(reportTasksWithOwnRecipients, plgOverviewRecipientTasks...)
	if alertsEnabled && emailBaseURL == "" && (len(alertRecipients) > 0 || len(tasksWithRecipients) > 0 || len(reportTasksWithOwnRecipients) > 0) {
		slog.Error("failure alert recipients are configured but EMAIL_BASE_URL is not; refusing to start since those alerts could never actually send",
			"alertRecipientsSet", len(alertRecipients) > 0, "tasksWithOwnRecipients", tasksWithRecipients,
			"reportTasksWithOwnRecipients", reportTasksWithOwnRecipients)
		os.Exit(1)
	}

	// Every report task takes --recipients/--cc on --run-now. A report task
	// added to reportTaskNames without the hook is a code error: stop rather
	// than leave it out quietly.
	runNowReportTasks := reportTaskNamesFor(productDiscussionReportsEnabled)
	if acpExcludedEnabled {
		runNowReportTasks = append(runNowReportTasks, acpexcludedscan.TaskName)
	}
	if plgOverviewEnabled {
		runNowReportTasks = append(runNowReportTasks, plgoverview.TaskName)
	}
	if missing := tasksMissingReportRunNow(tasks, runNowReportTasks); len(missing) > 0 {
		slog.Error("report tasks without the run-now recipient override", "tasks", missing)
		os.Exit(1)
	}

	// A tryout runs one named task's handler once, right now, outside its
	// schedule and without touching the ledger, so the run is neither
	// recorded as the period's success nor retried. It exists to see a
	// report land -- which is why it refuses to run unless that task has
	// debug recipients: a tryout is for checking, and checking must not
	// reach the real audience. The process exits once the handler returns;
	// the engine never ticks. In Choreo: add the task's "debug" list to
	// SUB_CRON_RECIPIENTS, set TRYOUT_TASK, run the task once by hand, read
	// the log and the debug inbox, then remove both.
	if runNow != nil {
		handler, settings, err := resolveRunNow(tasks, *runNow)
		if err != nil {
			slog.Error("run-now refused", "err", err)
			os.Exit(1)
		}
		runOnDemand(runNow.Task, handler, settings)
		return
	}
	if tryout := strings.TrimSpace(os.Getenv("TRYOUT_TASK")); tryout != "" {
		if reason := tryoutRefusal(tryout); reason != "" {
			slog.Error("TRYOUT_TASK refused", "task", tryout, "reason", reason)
			os.Exit(1)
		}
		runTryout(tasks, tryout, debugFor(recipientOverrides, tryout), alertsEnabled)
		return
	}

	engineTasks := tasks
	if autoclosureUnscheduled {
		engineTasks = withoutTask(engineTasks, autoclosureTaskName)
	}
	if incidentAutocloseUnscheduled {
		engineTasks = withoutTask(engineTasks, incidentAutocloseTaskName)
	}
	eng := engine.New(engineTasks, ledgerClient, emailClient, driverInterval, alertRecipients, alertsEnabled)

	// No app-level execution timeout here — Choreo's own Scheduled Task
	// execution-time limit already bounds how long one invocation can run.
	// signal.NotifyContext instead cancels this context the moment Choreo
	// sends SIGTERM (whether that's from its own timeout firing, a
	// redeploy, or a manual stop), so in-flight HTTP calls to entity-service
	// abort promptly and this process can log/exit cleanly, rather than
	// being cut off mid-request with no chance to react.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	start := time.Now()
	eng.Tick(ctx, start)
	slog.Info("tick complete", "elapsed", time.Since(start).String())
}

// acpTaskName is the acp_closure sub-cron's ledger key.
const acpTaskName = "acp_closure"

// acpReopenCheckTaskName is the acp_reopen_check sub-cron's ledger key.
const acpReopenCheckTaskName = "acp_reopen_check"

// acpReopenCheckCallTimeout bounds one page of the reopen check: longer than
// the client's usual 25 seconds, since entity-service checks several
// projects (a few Salesforce calls each) per page.
const acpReopenCheckCallTimeout = 2 * time.Minute

// acpReopenCheckTask builds the acp_reopen_check task. Called only when
// ACP_REOPEN_CHECK_ENABLED=true.
func acpReopenCheckTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret string, entityServiceScopes []string,
	scheduleOverrides map[string]string, recipientOverrides map[string]subCronRecipients) registry.Task {
	client, err := acpentity.NewClient(acpentity.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
		Timeout:      acpReopenCheckCallTimeout,
	})
	if err != nil {
		slog.Error("invalid entity-service configuration for the ACP reopen check; refusing to start", "err", err)
		os.Exit(1)
	}
	to, cc := recipientsFor(recipientOverrides, acpReopenCheckTaskName)
	return registry.Task{
		// 03:30 UTC is 09:00 in Colombo, every day: half an hour before
		// acp_closure, so a project reopened here is not sent a reminder.
		Name:         acpReopenCheckTaskName,
		Schedule:     scheduleFor(scheduleOverrides, acpReopenCheckTaskName, "30 3 * * *"),
		Handler:      acp.RunReopenCheck(client),
		RetryBackoff: acpRetryBackoff,
		MaxAttempts:  acpMaxAttempts,
		To:           to,
		Cc:           cc,
	}
}

// productDiscussionReconcileEnabled: the reconcile is off unless
// PRODUCT_DISCUSSION_RECONCILE_ENABLED is true (envBool's usual parsing; an unparseable value
// keeps the default, off), so the feature arrives with configuration only.
func productDiscussionReconcileEnabled() bool {
	return envBool("PRODUCT_DISCUSSION_RECONCILE_ENABLED", false)
}

// productDiscussionWebhookRedeliveryEnabled: off unless
// PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED is true.
func productDiscussionWebhookRedeliveryEnabled() bool {
	return envBool("PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED", false)
}

// productDiscussionReconcileCallTimeout bounds one call of the reconciliation:
// entity-service works up to its own request deadline per call (it stops short of
// it and answers with a cursor), so a call can take most of a minute.
const productDiscussionReconcileCallTimeout = 2 * time.Minute

// productDiscussionReconcileTask builds the product_discussion_reconcile task. Called only
// when PRODUCT_DISCUSSION_RECONCILE_ENABLED=true.
func productDiscussionReconcileTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret string, entityServiceScopes []string,
	scheduleOverrides map[string]string, recipientOverrides map[string]subCronRecipients, driverInterval time.Duration) registry.Task {
	// The shared OAUTH2_* client; its id must be in entity-service's M2M_CLIENT_IDS
	// (the route is for a service credential only).
	client, err := acpentity.NewClient(acpentity.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
		Timeout:      productDiscussionReconcileCallTimeout,
	})
	if err != nil {
		slog.Error("invalid entity-service configuration for the product discussion reconcile; refusing to start", "err", err)
		os.Exit(1)
	}
	to, cc := recipientsFor(recipientOverrides, productdiscussions.TaskName)
	sched := scheduleFor(scheduleOverrides, productdiscussions.TaskName, productdiscussions.DefaultSchedule)
	// A schedule (SUB_CRON_SCHEDULES) whose firings leave no room for one call
	// would fail every run at its first call, with an alert each time.
	if err := productdiscussions.CheckSchedule(sched, productDiscussionReconcileCallTimeout, time.Now().UTC()); err != nil {
		slog.Error("invalid product discussion reconcile schedule; refusing to start", "err", err)
		os.Exit(1)
	}
	return registry.Task{
		Name:     productdiscussions.TaskName,
		Schedule: sched,
		Handler:  productdiscussions.RunReconcile(client, entityServiceBaseURL, sched, productDiscussionReconcileCallTimeout, engine.StaleClaimAfter(driverInterval)),
		// No retry: a failed or cut-short run is not retried; the next hourly period's
		// run starts from the beginning and does the same work (a retry could also
		// overlap that run).
		MaxAttempts: 1,
		To:          to,
		Cc:          cc,
	}
}

// productDiscussionSLASnapshotEnabled: off unless
// PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED is true.
func productDiscussionSLASnapshotEnabled() bool {
	return envBool("PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED", false)
}

// productDiscussionSLASnapshotTask builds the product_discussion_sla_snapshot task. Called
// only when PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED=true.
func productDiscussionSLASnapshotTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret string, entityServiceScopes []string,
	scheduleOverrides map[string]string, recipientOverrides map[string]subCronRecipients) registry.Task {
	client, err := acpentity.NewClient(acpentity.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
		Timeout:      productdiscussions.SLASnapshotCallTimeout,
	})
	if err != nil {
		slog.Error("invalid entity-service configuration for the product discussion SLA snapshot; refusing to start", "err", err)
		os.Exit(1)
	}
	to, cc := recipientsFor(recipientOverrides, productdiscussions.SLASnapshotTaskName)
	return registry.Task{
		Name:     productdiscussions.SLASnapshotTaskName,
		Schedule: scheduleFor(scheduleOverrides, productdiscussions.SLASnapshotTaskName, productdiscussions.SLASnapshotDefaultSchedule),
		Handler:  productdiscussions.RunSLASnapshot(client, entityServiceBaseURL, productdiscussions.SLASnapshotCallTimeout),
		// No retry: tomorrow's run takes the next snapshot.
		MaxAttempts: 1,
		To:          to,
		Cc:          cc,
	}
}

// productDiscussionWebhookRedeliveryTask builds the product_discussion_webhook_redelivery
// task. Called only when PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED=true.
func productDiscussionWebhookRedeliveryTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret string, entityServiceScopes []string,
	scheduleOverrides map[string]string, recipientOverrides map[string]subCronRecipients, driverInterval time.Duration) registry.Task {
	// One call bounds the run: at most 2 minutes, and within the ledger's stale-claim
	// window less the reconcile's safety margin (see productdiscussions.RedeliveryTimeout).
	timeout := productdiscussions.RedeliveryTimeout(engine.StaleClaimAfter(driverInterval))
	client, err := acpentity.NewClient(acpentity.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
		Timeout:      timeout,
	})
	if err != nil {
		slog.Error("invalid entity-service configuration for the product discussion webhook redelivery; refusing to start", "err", err)
		os.Exit(1)
	}
	to, cc := recipientsFor(recipientOverrides, productdiscussions.RedeliveryTaskName)
	return registry.Task{
		Name:     productdiscussions.RedeliveryTaskName,
		Schedule: scheduleFor(scheduleOverrides, productdiscussions.RedeliveryTaskName, productdiscussions.RedeliveryDefaultSchedule),
		Handler:  productdiscussions.RunWebhookRedelivery(client, entityServiceBaseURL, timeout),
		// No retry: the next hourly run does the work again.
		MaxAttempts: 1,
		To:          to,
		Cc:          cc,
	}
}

// acpRetryBackoff is how long a failed ACP run waits before it is retried.
// Longer than the driver's hour on purpose: a retry re-sends a notice whose
// email went out but whose CSM record failed, so fewer retries mean fewer
// such duplicates, and 4 hours still lands in the same working day.
const acpRetryBackoff = 4 * time.Hour

// acpMaxAttempts allows each ACP task one retry per day. For acp_closure a
// retry can send a project's notice again (its email went out, its CSM record
// failed), so the rest waits for the next weekday's run; the failure alert
// says so. For acp_reopen_check a retry repeats nothing, but a failure that
// lasts (entity-service's reopen not enabled yet, a 404 or 403, during the
// rollout) would otherwise alert every 4 hours; tomorrow's run catches up.
const acpMaxAttempts = 2

// acpExcludedProjectsReportTask builds the acp_excluded_projects_report task.
// Called only when ACP_EXCLUDED_PROJECTS_REPORT_ENABLED=true. The bool says
// whether the task has a configured audience, for the EMAIL_BASE_URL check.
//
// ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL optionally links the project
// key and name to the CSM portal page; non-https refuses to start. Unset, the
// report uses CSM_PORTAL_WEB_BASE_URL (sharedPortalBase, already checked).
func acpExcludedProjectsReportTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret string, entityServiceScopes []string,
	emailClient notify.Sender, alertsEnabled bool, sharedPortalBase string,
	scheduleOverrides map[string]string, recipientOverrides map[string]subCronRecipients) (registry.Task, bool) {
	client, err := acpentity.NewClient(acpentity.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("invalid entity-service configuration for the ACP excluded projects report; refusing to start", "err", err)
		os.Exit(1)
	}
	portalBase := strings.TrimRight(os.Getenv("ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL"), "/")
	if portalBase != "" {
		if err := httpsec.RequireSecureURL(portalBase); err != nil {
			slog.Error("invalid ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL", "err", err)
			os.Exit(1)
		}
	}
	portalBase = reportPortalBase(portalBase, sharedPortalBase)

	to, cc := recipientsFor(recipientOverrides, acpexcludedscan.TaskName)
	if len(to) == 0 {
		to = acpExcludedRecipients(splitComma(os.Getenv("ACP_STANDING_CC_RECIPIENTS")), envBool("ACP_ALLOW_NON_WSO2_RECIPIENTS", false))
	}
	email := notify.ForReport(emailClient, debugFor(recipientOverrides, acpexcludedscan.TaskName))
	opts := acpexcludedscan.Options{PortalBaseURL: portalBase, EmailsEnabled: alertsEnabled}
	return registry.Task{
		Name:     acpexcludedscan.TaskName,
		Schedule: scheduleFor(scheduleOverrides, acpexcludedscan.TaskName, acpexcludedscan.DefaultSchedule),
		Handler:  acpexcludedscan.SendReport(client, email, to, cc, opts),
		// --recipients/--cc of a manual run-now only; see reportRunNow.
		RunNowFlags: reportRunNowFlags,
		RunNowNarrow: reportRunNow(email, emailClient,
			func(sender notify.Sender, rec []string) func(ctx context.Context) error {
				return acpexcludedscan.SendReport(client, sender, orRecipients(to, rec), cc, opts)
			}),
	}, len(to) > 0
}

// plgOverviewReportTask builds the plg_overview_report task. Called only when
// PLG_OVERVIEW_REPORT_ENABLED=true. The bool says whether the task has a configured audience, for
// the EMAIL_BASE_URL check.
//
// The owners' emails come from the Cloud Directory (the CLOUD_API_* settings of the registration
// validation); without CLOUD_API_BASE_URL the table is sent without them and says so.
// PLG_OVERVIEW_REPORT_DAYS (default 7) and PLG_OVERVIEW_REPORT_MAX_ROWS (default 200) tune it.
func plgOverviewReportTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret string, entityServiceScopes []string,
	emailClient notify.Sender, alertsEnabled bool,
	scheduleOverrides map[string]string, recipientOverrides map[string]subCronRecipients) (registry.Task, bool) {
	client, err := plgoverview.NewClient(plgoverview.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("invalid entity-service configuration for the PLG overview report; refusing to start", "err", err)
		os.Exit(1)
	}
	// A typed nil in an interface would not be nil, so the directory is set only when there is one.
	var directory plgoverview.Directory
	if os.Getenv("CLOUD_API_BASE_URL") != "" {
		directory = newRegionalDirectory()
	} else {
		slog.Warn("PLG overview report: CLOUD_API_BASE_URL is not set; the table is sent without the owners' emails")
	}

	to, cc := recipientsFor(recipientOverrides, plgoverview.TaskName)
	email := notify.ForReport(emailClient, debugFor(recipientOverrides, plgoverview.TaskName))
	opts := plgoverview.Options{
		EmailsEnabled: alertsEnabled,
		Days:          envInt("PLG_OVERVIEW_REPORT_DAYS", 0),
		MaxRows:       envInt("PLG_OVERVIEW_REPORT_MAX_ROWS", 0),
	}
	return registry.Task{
		Name:     plgoverview.TaskName,
		Schedule: scheduleFor(scheduleOverrides, plgoverview.TaskName, plgoverview.DefaultSchedule),
		Handler:  plgoverview.SendReport(client, directory, email, to, cc, opts, time.Now),
		// --recipients/--cc of a manual run-now only; see reportRunNow.
		RunNowFlags: reportRunNowFlags,
		RunNowNarrow: reportRunNow(email, emailClient,
			func(sender notify.Sender, rec []string) func(ctx context.Context) error {
				return plgoverview.SendReport(client, directory, sender, orRecipients(to, rec), cc, opts, time.Now)
			}),
	}, len(to) > 0
}

// acpExcludedRecipients is the excluded-projects report's audience: the ACP
// standing list, with each address kept only when it ends in @wso2.com unless
// allowNonWSO2 is set, the same staging safeguard every ACP mail applies.
func acpExcludedRecipients(standing []string, allowNonWSO2 bool) []string {
	if allowNonWSO2 {
		return standing
	}
	var out []string
	for _, a := range standing {
		if strings.HasSuffix(strings.ToLower(a), "@wso2.com") {
			out = append(out, a)
		}
	}
	return out
}

// acpTask builds the acp_closure task from the ACP_* settings, stopping
// startup on a missing or unsafe one: a task that fails every weekday is
// worse than one that never starts. Called only when ACP_ENABLED=true.
func acpTask(entityServiceBaseURL, oauthTokenURL, oauthClientID, oauthClientSecret string, entityServiceScopes []string,
	emailClient notify.Sender, emailBaseURL string, alertsEnabled bool,
	scheduleOverrides map[string]string, recipientOverrides map[string]subCronRecipients) registry.Task {
	// CSM: entity-service itself, with this component's shared credentials.
	// Its client id must be in entity-service's M2M_CLIENT_IDS, or every
	// notice and suspension write (PATCH /projects/{id}) is refused.
	csmClient, err := acpentity.NewClient(acpentity.Config{
		BaseURL:      entityServiceBaseURL,
		TokenURL:     oauthTokenURL,
		ClientID:     oauthClientID,
		ClientSecret: oauthClientSecret,
		Scopes:       entityServiceScopes,
	})
	if err != nil {
		slog.Error("invalid entity-service configuration for ACP; refusing to start", "err", err)
		os.Exit(1)
	}

	// The unsafe combinations are refused here, not warned about: see
	// acpConfig.
	debug := debugFor(recipientOverrides, acpTaskName)
	cfg, warnings, err := acpConfig(readACPSettings(alertsEnabled, emailBaseURL, debug))
	for _, w := range warnings {
		slog.Warn("ACP configuration warning", "warning", w)
	}
	if err != nil {
		slog.Error("unsafe ACP configuration; refusing to start", "err", err)
		os.Exit(1)
	}

	// Salesforce: sales-entity-service, with its own client credentials. It is
	// read by the live path and written by a suspension (State__c). With
	// ACP_SALES_ENTITY_READS=off nothing is read, so a dry run builds no client
	// and needs no ACP_SALES_ENTITY_* setting; a real run still needs it for the
	// write.
	var salesEntity acp.SalesEntity
	if !cfg.NoSalesEntityReads || !cfg.DryRun {
		salesEntityClient, err := salesentity.NewClient(salesentity.Config{
			BaseURL:      mustEnv("ACP_SALES_ENTITY_BASE_URL"),
			TokenURL:     mustEnv("ACP_SALES_ENTITY_TOKEN_URL"),
			ClientID:     mustEnv("ACP_SALES_ENTITY_CLIENT_ID"),
			ClientSecret: mustEnv("ACP_SALES_ENTITY_CLIENT_SECRET"),
			Scopes:       strings.Fields(os.Getenv("ACP_SALES_ENTITY_SCOPES")),
		})
		if err != nil {
			slog.Error("invalid ACP_SALES_ENTITY_* configuration; refusing to start", "err", err)
			os.Exit(1)
		}
		salesEntity = salesEntityClient
	}

	to, cc := recipientsFor(recipientOverrides, acpTaskName)
	clients := acp.Clients{
		CSM:         csmClient,
		SalesEntity: salesEntity,
		// A "debug" list in SUB_CRON_RECIPIENTS sends every notice there
		// instead, the same as a report task's debug mail mode.
		Email: notify.ForReport(emailClient, debug),
	}
	// An on-demand run uses the configured settings narrowed by --dry-run and
	// --limit, which can only tighten them (narrowACP).
	runNowNarrow := func(o registry.RunNowOptions) (func(ctx context.Context) error, []any, error) {
		runCfg, err := narrowACP(cfg, o, len(debug) > 0)
		if err != nil {
			return nil, nil, err
		}
		return acp.Run(clients, runCfg),
			[]any{"dryRun", runCfg.DryRun, "emailEnabled", runCfg.EmailEnabled, "dailyLimit", runCfg.DailyLimit}, nil
	}
	return registry.Task{
		// 04:00 UTC is 09:30 in Colombo, Monday to Friday. The handler also
		// skips a weekend in Colombo time, for a retry that lands on one.
		Name:         acpTaskName,
		Schedule:     scheduleFor(scheduleOverrides, acpTaskName, "0 4 * * 1-5"),
		Handler:      acp.Run(clients, cfg),
		RunNowNarrow: runNowNarrow,
		RunNowFlags:  []string{"--dry-run", "--limit", "--full-sweep"},
		RetryBackoff: acpRetryBackoff,
		MaxAttempts:  acpMaxAttempts,
		To:           to,
		Cc:           cc,
	}
}

// parseStringMap decodes a flat JSON object of string values, the same shape
// and the same failure philosophy as parseSubCronSchedules: a malformed value
// is logged and treated as empty rather than stopping the component.
//
// The consequences differ per caller and are handled by the caller, not here.
// An unparseable CLOUD_STATUS_WEBHOOK_URLS leaves every cloud unroutable, and
// each undeliverable webhook is then recorded with a reason and surfaces in
// the failure alert -- loud, but not a crash loop, and every OTHER scheduled
// task in this component keeps running.
func parseStringMap(name, raw string) map[string]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		slog.Error("ignoring malformed configuration value; treating it as unset", "key", name, "err", err)
		return nil
	}
	return out
}

// autoclosureTemplates reads AUTOCLOSURE_TEMPLATES. Unlike the other maps here,
// a malformed value stops startup: treating it as unset would silently post the
// built-in wording to customers instead of the wording the operator meant.
func autoclosureTemplates() map[string]string {
	raw := os.Getenv("AUTOCLOSURE_TEMPLATES")
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		slog.Error("AUTOCLOSURE_TEMPLATES is not a JSON object of strings; refusing to start", "err", err)
		os.Exit(1)
	}
	return out
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		slog.Error("required environment variable is not set", "key", key)
		os.Exit(1)
	}
	return v
}

// parseSubCronSchedules decodes SUB_CRON_SCHEDULES, a JSON object mapping a
// registered task's Name to a cron schedule override — one shared config
// value for every task in the registry, rather than a dedicated env var per
// task name that would need inventing again for every new sub-cron added
// here. A missing or malformed value logs a warning and yields no
// overrides, so every task just falls back to its own hardcoded default
// schedule — mirrors integrations/csm-notification-service's own
// parseGoogleChatSpaces (same "optional JSON env var, log and fall back on
// a bad value" shape).
func parseSubCronSchedules(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	var overrides map[string]string
	if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
		slog.Error("failed to parse SUB_CRON_SCHEDULES; every task will use its own hardcoded default schedule", "err", err)
		return nil
	}
	return overrides
}

// scheduleFor returns overrides[taskName] if present and non-empty,
// otherwise def. def is still what ships when SUB_CRON_SCHEDULES doesn't
// mention taskName at all — every registered task keeps a sensible
// hardcoded default in code; SUB_CRON_SCHEDULES only ever overrides it.
func scheduleFor(overrides map[string]string, taskName, def string) string {
	if s, ok := overrides[taskName]; ok && s != "" {
		return s
	}
	return def
}

// subCronRecipients is the per-task shape decoded from SUB_CRON_RECIPIENTS.
type subCronRecipients struct {
	To []string `json:"to"`
	Cc []string `json:"cc"`
	// Debug, when set on a report-style task, puts that report in debug
	// mail mode -- see notify.ForReport. Ignored on a task that sends no
	// report of its own. Also what TRYOUT_TASK requires.
	Debug []string `json:"debug"`
}

// parseSubCronRecipients decodes SUB_CRON_RECIPIENTS, a JSON object mapping
// a registered task's Name to {"to": [...], "cc": [...]} — the config-driven
// counterpart to SUB_CRON_SCHEDULES, so a sub-cron's failure audience lives
// in .env next to its cadence, not hardcoded as registry.Task{To, Cc}
// literals in this file. A task not mentioned here just gets nil To/Cc —
// its failures still reach the standing ALERT_RECIPIENTS list (see
// engine.Engine.AlertRecipients' own doc comment), it just has no
// additional audience of its own. A missing or malformed value logs a
// warning and yields no per-task recipients at all, the same
// fail-safe-not-fail-closed shape parseSubCronSchedules uses.
func parseSubCronRecipients(raw string) map[string]subCronRecipients {
	if raw == "" {
		return nil
	}
	var overrides map[string]subCronRecipients
	if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
		slog.Error("failed to parse SUB_CRON_RECIPIENTS; every task will have no per-task alert recipients", "err", err)
		return nil
	}
	return overrides
}

// recipientsFor returns overrides[taskName]'s To/Cc, or nil, nil if
// taskName isn't mentioned in overrides at all.
func recipientsFor(overrides map[string]subCronRecipients, taskName string) (to, cc []string) {
	r := overrides[taskName]
	return r.To, r.Cc
}

// debugFor returns a task's "debug" list from SUB_CRON_RECIPIENTS, trimmed
// and blank-free; nil when the task has none.
func debugFor(overrides map[string]subCronRecipients, taskName string) []string {
	var out []string
	for _, a := range overrides[taskName].Debug {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// isTryoutOf is whether this process is a tryout (TRYOUT_TASK) of task.
func isTryoutOf(task, tryout string) bool {
	return strings.TrimSpace(tryout) == task
}

// tryoutRefusal is why a task may not be tried out, or "" when it may.
// rota_manual_reminder claims the waiting "Send now" requests from the Rota
// Access card: a tryout would send them to the debug list and report them
// sent, so the rota never gets them. The card's "Send a test to me" is the
// safe way to see what it sends.
func tryoutRefusal(task string) string {
	if task == "rota_manual_reminder" {
		return "it would claim real \"Send now\" requests and report them sent; use the Rota Access card's \"Send a test to me\" instead"
	}
	return ""
}

// tasksWithDebugRecipients names every task whose SUB_CRON_RECIPIENTS entry
// carries a debug list, sorted, for the startup warning.
func tasksWithDebugRecipients(overrides map[string]subCronRecipients) []string {
	var names []string
	for name := range overrides {
		if len(debugFor(overrides, name)) > 0 {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// migrationCaseMaxOlderThanDays mirrors entity-service's own cap on the
// scan's olderThanDays (ten years); see its MigrationCaseReportMaxOlderThanDays.
const migrationCaseMaxOlderThanDays = 3650

// runTryout runs the task named name once and exits the process: 0 when the
// handler returned nil, 1 when it failed or when the tryout was refused.
// It is refused unless the task has debug recipients, since the only thing
// a tryout must never do is send a real report to real people on
// somebody's say-so; and it warns, rather than refuses, when
// ALERTS_ENABLED is false, because every report task then succeeds without
// sending anything, which is a confusing way to learn nothing.
func runTryout(tasks []registry.Task, name string, debugRecipients []string, emailsEnabled bool) {
	if len(debugRecipients) == 0 {
		slog.Error("TRYOUT_TASK is set but the task has no \"debug\" list in SUB_CRON_RECIPIENTS; refusing: a tryout sends to the debug recipients only",
			"task", name)
		os.Exit(1)
	}
	var names []string
	var task *registry.Task
	for i := range tasks {
		names = append(names, tasks[i].Name)
		if tasks[i].Name == name {
			task = &tasks[i]
		}
	}
	if task == nil {
		slog.Error("TRYOUT_TASK names no registered task", "task", name, "registered", names)
		os.Exit(1)
	}
	if !emailsEnabled {
		slog.Warn("tryout with ALERTS_ENABLED=false: report tasks send nothing in that mode, so expect no email", "task", name)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Warn("tryout: running the task once, outside its schedule and the ledger",
		"task", name, "debugRecipients", len(debugRecipients))
	start := time.Now()
	if err := task.Handler(ctx); err != nil {
		slog.Error("tryout failed", "task", name, "elapsed", time.Since(start).String(), "err", err)
		os.Exit(1)
	}
	slog.Info("tryout complete", "task", name, "elapsed", time.Since(start).String())
}

// runOnDemand runs a --run-now task's handler once, outside the schedule and
// the ledger, and exits the process: 0 on success, 1 on failure. Unlike
// runTryout it is real: it reaches the task's real recipients (or its debug list
// if it has one, as a scheduled run does), and the settings it logs are the ones
// it acts with.
func runOnDemand(name string, handler func(ctx context.Context) error, settings []any) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Warn("run-now: running the task once for real, outside its schedule and the ledger",
		append([]any{"task", name}, settings...)...)
	start := time.Now()
	if err := handler(ctx); err != nil {
		slog.Error("run-now failed", "task", name, "elapsed", time.Since(start).String(), "err", err)
		os.Exit(1)
	}
	slog.Info("run-now complete", "task", name, "elapsed", time.Since(start).String())
}

// periodStart returns the scheduled firing time a run of expr made now belongs
// to: the period key the engine claims it under (schedule.PeriodKey), and so
// the same for every retry of that run. The schedule is checked at startup, so
// the error is not expected; now is the fallback all the same.
func periodStart(expr string) func() time.Time {
	return func() time.Time {
		now := time.Now()
		if p, err := schedule.PeriodKey(expr, now); err == nil {
			return p
		}
		return now
	}
}

// parseRotations reads a rota reminder's shift list, "CODE=Name,CODE=Name": the
// shift codes the task announces and the rotation name the email shows for
// each. A malformed entry stops startup: a reminder that silently drops a
// rotation is worse than one that never starts.
func parseRotations(key, raw string) map[string]string {
	out := map[string]string{}
	for _, entry := range splitComma(raw) {
		code, name, ok := strings.Cut(entry, "=")
		code, name = strings.TrimSpace(code), strings.TrimSpace(name)
		if !ok || code == "" || name == "" {
			slog.Error("malformed rota reminder shift list; expected CODE=Name,CODE=Name", "key", key, "entry", entry)
			os.Exit(1)
		}
		out[code] = name
	}
	if len(out) == 0 {
		slog.Error("empty rota reminder shift list", "key", key)
		os.Exit(1)
	}
	return out
}

// parseRequired reads the weekend's required headcounts, "CODE=N,CODE=N": how
// many people each shift needs on each weekend day before the weekend is
// announced. A malformed entry stops startup, like the shift lists.
func parseRequired(key, raw string) map[string]int {
	out := map[string]int{}
	for _, entry := range splitComma(raw) {
		code, n, ok := strings.Cut(entry, "=")
		code = strings.TrimSpace(code)
		count, err := strconv.Atoi(strings.TrimSpace(n))
		if !ok || code == "" || err != nil || count < 0 {
			slog.Error("malformed rota reminder headcount list; expected CODE=N,CODE=N", "key", key, "entry", entry)
			os.Exit(1)
		}
		out[code] = count
	}
	return out
}

// envString returns the given environment variable, or def if unset or blank.
func envString(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// envBool returns the given environment variable parsed with
// strconv.ParseBool (accepts "true"/"false"/"1"/"0"/"t"/"f", etc.), or def
// if unset or malformed.
func envBool(key string, def bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		slog.Warn("environment variable is not a valid boolean; using default", "key", key, "value", v, "default", def)
		return def
	}
	return b
}

// envDuration returns the given environment variable parsed with
// time.ParseDuration (e.g. "1h", "5m"), or def if unset or malformed.
func envDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		slog.Warn("environment variable is not a valid positive duration; using default", "key", key, "value", v, "default", def)
		return def
	}
	return d
}

// maxRetentionDays is the largest value envDays accepts: the most whole
// days that fit in a time.Duration (an int64 count of nanoseconds) without
// overflowing. A larger value wraps around to a negative duration, which
// would turn a retention window into a future cleanup cutoff and delete
// every already-resolved row instead of none of them.
const maxRetentionDays = int64(math.MaxInt64) / int64(24*time.Hour)

// envDays returns the given environment variable, parsed as a positive
// whole number of days and converted to a time.Duration, or defDays if
// unset, malformed, or too large to convert without overflowing. A plain
// integer is friendlier for a "how many days of history to keep" setting
// than requiring Go duration syntax like "720h".
func envDays(key string, defDays int) time.Duration {
	def := time.Duration(defDays) * 24 * time.Hour
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 || n > maxRetentionDays {
		slog.Warn("environment variable is not a valid positive number of days; using default", "key", key, "value", v, "defaultDays", defDays)
		return def
	}
	return time.Duration(n) * 24 * time.Hour
}

// envInt returns the given environment variable parsed as a non-negative
// integer, or def if unset or malformed (logged, not fatal: a typo in a tuning
// knob must not stop every other task in this component from running).
func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		slog.Warn("environment variable is not a valid non-negative integer; using default", "key", key, "value", v, "default", def)
		return def
	}
	return n
}

// reportPortalBase is a monthly usage report's CSM portal base URL: its own
// setting (own, already trimmed and checked) when set, otherwise the shared
// CSM_PORTAL_WEB_BASE_URL (shared, already trimmed and checked). Both empty
// leaves account and project names as plain text.
func reportPortalBase(own, shared string) string {
	if own != "" {
		return own
	}
	return shared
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

// amUsageAllowedDomains is the account manager emails' recipient domain
// list: its own setting, or, when that is unset or empty, the EOL report's,
// so the guardrail is not lost by leaving the new name out.
func amUsageAllowedDomains(own, eolFallback string) []string {
	if d := splitComma(own); len(d) > 0 {
		return d
	}
	return splitComma(eolFallback)
}

// loadDotEnv reads a .env file and sets any unset environment variables
// from it. Silently ignored if the file does not exist; logs a warning for
// any other error. Mirrors integrations/csm-notification-service's own
// cmd/server/main.go helper of the same name.
func loadDotEnv(path string) {
	f, err := os.Open(path) // #nosec G304 -- path is always the hardcoded literal ".env" at the only call site
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("loadDotEnv: failed to open .env file", "err", err)
		}
		return
	}
	defer func() { _ = f.Close() }()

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
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if _, present := os.LookupEnv(k); !present {
			_ = os.Setenv(k, v)
		}
	}
	if err := scanner.Err(); err != nil {
		slog.Warn("loadDotEnv: error reading .env file", "err", err)
	}
}

// newRegionalDirectory builds the Cloud Directory clients for the owner's email
// lookup. The CLOUD_API_* settings are the US (default) Cloud, which also answers
// an organisation with no region or one that is neither us nor eu. The EU Cloud has
// its own base URL, token URL and client secret (CLOUD_API_EU_*); the client id and
// scopes are shared. Setting only part of the EU group refuses to start.
func newRegionalDirectory() *plgvalidation.RegionalDirectory {
	clientID := mustEnv("CLOUD_API_CLIENT_ID")
	scopes := splitComma(os.Getenv("CLOUD_API_SCOPES"))
	path := envString("CLOUD_API_USER_EMAIL_PATH", "/users/{userId}/email")
	build := func(region, baseURL, tokenURL, secret string) *plgvalidation.DirectoryClient {
		c, err := plgvalidation.NewDirectoryClient(plgvalidation.DirectoryConfig{
			Config: plgvalidation.Config{
				BaseURL: baseURL, TokenURL: tokenURL,
				ClientID: clientID, ClientSecret: secret, Scopes: scopes,
			},
			UserEmailPath: path,
		})
		if err != nil {
			slog.Error("failed to construct Cloud Directory client", "region", region, "err", err)
			os.Exit(1)
		}
		return c
	}
	us := build("us", os.Getenv("CLOUD_API_BASE_URL"), mustEnv("CLOUD_API_TOKEN_URL"), mustEnv("CLOUD_API_CLIENT_SECRET"))
	byRegion := map[string]*plgvalidation.DirectoryClient{"us": us}

	euBase, euToken, euSecret := os.Getenv("CLOUD_API_EU_BASE_URL"), os.Getenv("CLOUD_API_EU_TOKEN_URL"), os.Getenv("CLOUD_API_EU_CLIENT_SECRET")
	switch {
	case euBase != "" && euToken != "" && euSecret != "":
		byRegion["eu"] = build("eu", euBase, euToken, euSecret)
	case euBase != "" || euToken != "" || euSecret != "":
		slog.Error("the EU Cloud needs CLOUD_API_EU_BASE_URL, CLOUD_API_EU_TOKEN_URL and CLOUD_API_EU_CLIENT_SECRET together")
		os.Exit(1)
	default:
		slog.Warn("plg registration validation: no EU Cloud is configured; EU organisations are looked up on the US Cloud")
	}
	return plgvalidation.NewRegionalDirectory(us, byRegion)
}

func directoryOrNil(c *plgvalidation.RegionalDirectory) plgvalidation.Directory {
	if c == nil {
		return nil
	}
	return c
}

func classifierOrNil(c *plgvalidation.AIClient) plgvalidation.DomainClassifier {
	if c == nil {
		return nil
	}
	return c
}
