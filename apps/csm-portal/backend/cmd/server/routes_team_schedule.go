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
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// registerEngagementAllocationRoutes registers the customer engagement allocation
// routes.
func registerEngagementAllocationRoutes(route routeFunc, engagementAllocationHandler *handler.EngagementAllocationHandler) {
	// Customer engagement allocations: the list, one allocation, and the status
	// updates written against it. Pure pass-through; entity-service restricts all
	// of it to internal staff and lets only the allocated engineer post an update,
	// so posting is an ordinary write here with no ownership check of its own.
	route("POST /engagement-allocations/search", handler.PermView, engagementAllocationHandler.SearchEngagementAllocations)
	route("GET /engagement-allocations/{id}", handler.PermView, engagementAllocationHandler.GetEngagementAllocation)
	route("GET /engagement-allocations/{id}/updates", handler.PermView, engagementAllocationHandler.ListEngagementAllocationUpdates)
	route("POST /engagement-allocations/{id}/updates", handler.PermWrite, engagementAllocationHandler.CreateEngagementAllocationUpdate)
}

// registerTeamScheduleRoutes registers the Team Schedule routes: the rota reads and
// edits, public holidays, the paging chain and contacts, the SME Git issue
// alert settings, and rota generation.
func registerTeamScheduleRoutes(
	route routeFunc,
	scheduleHandler *handler.ScheduleHandler,
	pagingReadinessHandler *handler.PagingReadinessHandler,
	smeGitIssueAlertsHandler *handler.SMEGitIssueAlertsHandler,
	rotaGenerateHandler *handler.RotaGenerateHandler,
) {
	// Team Schedule. Most routes sit under view: any role that can see the
	// portal can see who is on the rota. The six rota reads use
	// PermViewSmeSchedule instead, which also admits product_team, narrowed
	// to its own SME teams by ScheduleHandler.WithSmeScope. Editing the rota
	// is a lead's job and has its own permissions.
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
	route("GET /team-schedule/paging-readiness", handler.PermView, pagingReadinessHandler.GetPagingReadiness)
	// Alert Settings SME tab: the SME leads called for a P0 Git issue opened
	// from a CRE case, and the settings. entity-service decides who may change it.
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
}

// registerCallAlertStopRoutes registers the routes that stop a running call chain.
func registerCallAlertStopRoutes(route routeFunc, callAlertStopHandler *handler.CallAlertStopHandler) {
	// "Stop call alerts": stop a running call chain by hand. entity-service
	// decides who may (rota admins, the portal admin, the CRE and CS heads,
	// and the Americas Team Lead for a case).
	// PermView, not PermWrite: a rota admin may be a Viewer, and the stop is
	// entity-service's check alone, as the permission read is.
	route("GET /call-alert-stops/permission", handler.PermView, callAlertStopHandler.GetPermission)
	route("POST /call-alert-stops", handler.PermView, callAlertStopHandler.Stop)
	route("GET /call-alert-chains", handler.PermView, callAlertStopHandler.ListChains)
}

// registerRotaAccessRoutes registers the rota access, team membership, rota reminder,
// case alert settings and ABT alert rule routes.
func registerRotaAccessRoutes(
	route routeFunc,
	rotaAccessHandler *handler.RotaAccessHandler,
	rotaReminderSettingsHandler *handler.RotaReminderSettingsHandler,
	rotaReminderRequestHandler *handler.RotaReminderRequestHandler,
	caseAlertSettingsHandler *handler.CaseAlertSettingsHandler,
	abtAlertRulesHandler *handler.ABTAlertRulesHandler,
) {
	// Rota access tab: rota admins (one family each) and each team's rota
	// marker. Granting rota admin is for the portal's admins -- a CSM admin by
	// sign-in role, or a portal admin by the global admin role in the
	// database, whom this guard cannot see -- so it is PermWrite and
	// entity-service decides. A team's marker is named by an admin, the
	// family's rota admin or the team's lead, likewise decided there.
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
	route("GET /team-schedule/reminder-settings/{family}", handler.PermView, rotaReminderSettingsHandler.GetRotaReminderSettings)
	route("PUT /team-schedule/reminder-settings/{family}", handler.PermWrite, rotaReminderSettingsHandler.PutRotaReminderSettings)
	// "Send now" on the same card: queued for the scheduled task's next run.
	// Asked for by a CSM admin or the family's rota admin; entity-service
	// decides. Its claim and report are the task's and are not proxied.
	route("GET /team-schedule/reminder-requests/{family}", handler.PermView, rotaReminderRequestHandler.ListRotaReminderRequests)
	route("POST /team-schedule/reminder-requests/{family}", handler.PermWrite, rotaReminderRequestHandler.CreateRotaReminderRequest)
	// Alert Settings tab settings: chat rooms, group routes and ladder values.
	// entity-service decides who may see or change them; the runtime read with
	// the webhook URLs opened is for csm-notification-service only and is not
	// proxied.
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
	route("GET /team-schedule/abt-alerts/rules", handler.PermView, abtAlertRulesHandler.ListABTAlertRules)
	route("POST /team-schedule/abt-alerts/rules", handler.PermWrite, abtAlertRulesHandler.CreateABTAlertRule)
	route("PATCH /team-schedule/abt-alerts/rules/{ruleId}", handler.PermWrite, abtAlertRulesHandler.UpdateABTAlertRule)
	route("DELETE /team-schedule/abt-alerts/rules/{ruleId}", handler.PermWrite, abtAlertRulesHandler.DeleteABTAlertRule)
	route("POST /team-schedule/abt-alerts/rules/{ruleId}/test", handler.PermWrite, abtAlertRulesHandler.TestABTAlertRule)
}
