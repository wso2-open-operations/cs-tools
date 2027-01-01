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
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// routeDeps is what NewRouter builds and the per-family route registration
// functions (routes_*.go) read: the request-scoped guards and every handler,
// service and repository a route needs. NewRouter fills it once, after all
// construction is done; the registration functions only read it.
type routeDeps struct {
	db                                  *pgxpool.Pool
	cfg                                 *config.Config
	accessSvc                           service.AccessService
	userHandler                         *handler.UserHandler
	savedFilterViewHandler              *handler.SavedFilterViewHandler
	customDashboardHandler              *handler.CustomDashboardHandler
	customDashboardShareHandler         *handler.CustomDashboardShareHandler
	customDashboardTeamShareHandler     *handler.CustomDashboardTeamShareHandler
	customDashboardLinkHandler          *handler.CustomDashboardLinkHandler
	eventPublishFailureHandler          *handler.EventPublishFailureHandler
	eventPublisher                      service.EventPublisherService
	slaStatusHandler                    *handler.SLAStatusHandler
	githubDeliveryHandler               *handler.GithubDeliveryHandler
	githubServiceRequestHandler         *handler.GithubServiceRequestHandler
	scheduledTaskRunHandler             *handler.ScheduledTaskRunHandler
	worklogReportHandler                *handler.WorklogReportHandler
	queryHourHandler                    *handler.QueryHourHandler
	alertIncidentMappingHandler         *handler.AlertIncidentMappingHandler
	pendingVerificationHandler          *handler.PendingVerificationHandler
	announcementRequestHandler          *handler.AnnouncementRequestHandler
	scheduleHandler                     *handler.ScheduleHandler
	publicHolidayHandler                *handler.PublicHolidayHandler
	holidayAvailabilityHandler          *handler.HolidayAvailabilityHandler
	engagementAllocationViewHandler     *handler.EngagementAllocationViewHandler
	rotaGenerateHandler                 *handler.RotaGenerateHandler
	rotaAccessHandler                   *handler.RotaAccessHandler
	caseEscalationAccessHandler         *handler.CaseEscalationAccessHandler
	scheduleReminderHandler             *handler.ScheduleReminderHandler
	rotaReminderSettingsHandler         *handler.RotaReminderSettingsHandler
	rotaReminderRequestHandler          *handler.RotaReminderRequestHandler
	teamMemberHandler                   *handler.TeamMemberHandler
	skillHandler                        *handler.SkillHandler
	pagingChainHandler                  *handler.PagingChainHandler
	smeGitIssueAlertHandler             *handler.SMEGitIssueAlertHandler
	smeGitIssueStatusHandler            *handler.SMEGitIssueStatusHandler
	caseGitIssueRecordHandler           *handler.CaseGitIssueRecordHandler
	caseAlertSettingsHandler            *handler.CaseAlertSettingsHandler
	migrationCaseReportHandler          *handler.MigrationCaseReportHandler
	deprecatedProductUsageReportHandler *handler.DeprecatedProductUsageReportHandler
	longOpenCaseReportHandler           *handler.LongOpenCaseReportHandler
	mttrReportHandler                   *handler.MTTRReportHandler
	runbookHandler                      *handler.RunbookHandler
	portalBannerHandler                 *handler.PortalBannerHandler
	productCatalogHandler               *handler.ProductCatalogHandler
	productRegressionReportHandler      *handler.ProductRegressionReportHandler
	eolProductUsageReportHandler        *handler.EolProductUsageReportHandler
	slaBreachReportHandler              *handler.SLABreachReportHandler
	customerHealthHandler               *handler.CustomerHealthHandler
	accountHandler                      *handler.AccountHandler
	teamHandler                         *handler.TeamHandler
	groupDetailHandler                  *handler.GroupDetailHandler
	salesforceEventHandler              *handler.SalesforceEventHandler
	salesforcePartnerHandler            *handler.SalesforcePartnerHandler
	salesforceAccountRefreshHandler     *handler.SalesforceAccountRefreshHandler
	acpReopenCheckHandler               *handler.ACPReopenCheckHandler
	membershipRegistrationHandler       *handler.MembershipRegistrationHandler
	onboardingStepHandler               *handler.OnboardingStepHandler
	storedAttachmentHandler             *handler.StoredAttachmentHandler
	projectMembershipHandler            *handler.ProjectMembershipHandler
	internalMemberHandler               *handler.InternalMemberHandler
	customerEngagementAllocationHandler *handler.CustomerEngagementAllocationHandler
	accountContactHandler               *handler.AccountContactHandler
	opportunityHandler                  *handler.OpportunityHandler
	invoiceHandler                      *handler.InvoiceHandler
	projectOpportunityLinkHandler       *handler.ProjectOpportunityLinkHandler
	projectHandler                      *handler.ProjectHandler
	projectConsumptionHandler           *handler.ProjectConsumptionHandler
	projectContactHandler               *handler.ProjectContactHandler
	projectUpdateHandler                *handler.ProjectUpdateHandler
	slaDurationPolicyHandler            *handler.SLADurationPolicyHandler
	projectMetadataHandler              *handler.ProjectMetadataHandler
	projectCaseStatsHandler             *handler.ProjectCaseStatsHandler
	projectStatsHandler                 *handler.ProjectStatsHandler
	productHandler                      *handler.ProductHandler
	productVersionHandler               *handler.ProductVersionHandler
	deploymentHandler                   *handler.DeploymentHandler
	kbArticleHandler                    *handler.KBArticleHandler
	kbManagerUserHandler                *handler.KBManagerUserHandler
	kbManagerGroupHandler               *handler.KBManagerGroupHandler
	knowledgeBaseHandler                *handler.KnowledgeBaseHandler
	deployedProductHandler              *handler.DeployedProductHandler
	caseSLARecalcHandler                *handler.CaseSLARecalcHandler
	caseHandler                         *handler.CaseHandler
	callRequestHandler                  *handler.CallRequestHandler
	caseGithubIssueHandler              *handler.CaseGithubIssueHandler
	escalationHandler                   *handler.EscalationHandler
	caseEscalationHandler               *handler.CaseEscalationHandler
	changeRequestHandler                *handler.ChangeRequestHandler
	timeCardHandler                     *handler.TimeCardHandler
	catalogHandler                      *handler.CatalogHandler
	autoclosureHandler                  *handler.AutoclosureHandler
	logCollectionHandler                *handler.LogCollectionHandler
	feedbackHandler                     *handler.FeedbackHandler
	productVulnerabilityHandler         *handler.ProductVulnerabilityHandler
	incidentHandler                     *handler.IncidentHandler
	problemHandler                      *handler.ProblemHandler
	incidentTaskHandler                 *handler.IncidentTaskHandler
	conversationHandler                 *handler.ConversationHandler
	outageNotificationHandler           *handler.OutageNotificationHandler
	outageCommunicationHandler          *handler.OutageCommunicationHandler
	outageHandler                       *handler.OutageHandler
	cloudStatusDashboardHandler         *handler.CloudStatusDashboardHandler
	cloudStatusHandler                  *handler.CloudStatusHandler
	availabilityHandler                 *handler.AvailabilityHandler
	globalHandler                       *handler.GlobalHandler
	instanceHandler                     *handler.InstanceHandler
	deploymentAirGapHandler             *handler.DeploymentAirGapHandler
	instanceIngestionHandler            *handler.InstanceIngestionHandler
	itServiceHandler                    *handler.ITServiceHandler
	serviceOfferingHandler              *handler.ServiceOfferingHandler
	groupHandler                        *handler.GroupHandler
	configurationItemHandler            *handler.ConfigurationItemHandler
	commentHandler                      *handler.CommentHandler
	taskSlaHandler                      *handler.TaskSlaHandler
	taskHandler                         *handler.TaskHandler
	guardCaseID                         func(http.HandlerFunc) http.HandlerFunc
	salesforceResyncHandler             *handler.SalesforceResyncHandler
	slaReportHandler                    *handler.SlaReportHandler
	wso2CloudRequestHandler             *handler.WSO2CloudRequestHandler
	wso2CloudMAUHandler                 *handler.WSO2CloudMAUHandler
	standardChangeHandler               *handler.StandardChangeHandler
	approvalRequestHandler              *handler.ApprovalRequestHandler
	abtAlertRuleHandler                 *handler.ABTAlertRuleHandler
	incidentAutocloseHandler            *handler.IncidentAutocloseHandler
	activeCaseSvc                       service.CaseService
	gitInternalsSLA                     service.WorkItemSLAEngine
	gitInternalsTagRule                 service.ProductDiscussionCaseTagRule
}
