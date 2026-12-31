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
	"encoding/json"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/dashboard"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/directory"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/notifications"
)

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
// AUTH_PRODUCT_CATALOG_MANAGER_ROLES, AUTH_CS_LEAD_ROLES,
// AUTH_PRODUCT_TEAM_ROLES and AUTH_PROJECT_STATE_MANAGER_ROLES are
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
// admin already holds PermManageProductCatalog regardless; cs_lead: admin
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
		// AUTH_CS_LEAD_ROLES, AUTH_PRODUCT_TEAM_ROLES or
		// AUTH_PROJECT_STATE_MANAGER_ROLES is a
		// normal, supported state (see this function's own doc comment for why
		// each is), so all of them deliberately bypass the roles() helper
		// to avoid adding themselves to the unset-variable warning below.
		SalesSolutions:        splitComma(os.Getenv("AUTH_SALES_SOLUTIONS_ROLES")),
		WorknoteCreator:       splitComma(os.Getenv("AUTH_WORKNOTE_CREATOR_ROLES")),
		CommentUpdater:        splitComma(os.Getenv("AUTH_COMMENT_UPDATER_ROLES")),
		OnboardingLead:        splitComma(os.Getenv("AUTH_ONBOARDING_LEAD_ROLES")),
		ProductCatalogManager: splitComma(os.Getenv("AUTH_PRODUCT_CATALOG_MANAGER_ROLES")),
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
//	                                         the real legacy-system flow this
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
