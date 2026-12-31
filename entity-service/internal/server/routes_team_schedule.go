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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// registerTeamScheduleRoutes registers the Team Schedule routes: the roster,
// public holidays, holiday availability, paging chains and contacts, call
// alerts, alert settings, rota access, reminders and rota generation.
func registerTeamScheduleRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db                          = d.db
		cfg                         = d.cfg
		accessSvc                   = d.accessSvc
		eventPublisher              = d.eventPublisher
		scheduleHandler             = d.scheduleHandler
		publicHolidayHandler        = d.publicHolidayHandler
		holidayAvailabilityHandler  = d.holidayAvailabilityHandler
		rotaGenerateHandler         = d.rotaGenerateHandler
		rotaAccessHandler           = d.rotaAccessHandler
		scheduleReminderHandler     = d.scheduleReminderHandler
		rotaReminderSettingsHandler = d.rotaReminderSettingsHandler
		rotaReminderRequestHandler  = d.rotaReminderRequestHandler
		teamMemberHandler           = d.teamMemberHandler
		pagingChainHandler          = d.pagingChainHandler
		smeGitIssueAlertHandler     = d.smeGitIssueAlertHandler
		smeGitIssueStatusHandler    = d.smeGitIssueStatusHandler
		caseAlertSettingsHandler    = d.caseAlertSettingsHandler
		abtAlertRuleHandler         = d.abtAlertRuleHandler
	)

	if scheduleHandler != nil {
		mux.HandleFunc("GET /team-schedule/catalogue", scheduleHandler.GetScheduleCatalogue)
		mux.HandleFunc("POST /team-schedule/assignments/search", scheduleHandler.SearchScheduleAssignments)
		mux.HandleFunc("POST /team-schedule/absences/search", scheduleHandler.SearchScheduleAbsences)
		mux.HandleFunc("POST /team-schedule/engagement-allocations/search", scheduleHandler.SearchScheduleEngagementAllocations)
		mux.HandleFunc("GET /team-schedule/on-duty", scheduleHandler.GetScheduleOnDuty)
	}
	if publicHolidayHandler != nil {
		mux.HandleFunc("POST /team-schedule/public-holidays/search", publicHolidayHandler.SearchPublicHolidays)
		mux.HandleFunc("GET /team-schedule/public-holidays", publicHolidayHandler.ListPublicHolidays)
		mux.HandleFunc("POST /team-schedule/public-holidays", publicHolidayHandler.AddPublicHolidays)
		mux.HandleFunc("DELETE /team-schedule/public-holidays/{country}/{date}", publicHolidayHandler.DeletePublicHoliday)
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
		// Stopping a running call alert by hand (migration 0325). The stop
		// goes out on the main shared topic, which every paging engine of
		// csm-notification-service reads.
		callAlertStops := handler.NewCallAlertStopHandler(service.NewCallAlertStopService(
			repository.NewPagingChainRepository(db), repository.NewCallAlertStopRepository(db), accessSvc, eventPublisher,
			cfg.AuthAdminRoles))
		mux.HandleFunc("GET /call-alert-stops/permission", callAlertStops.GetPermission)
		mux.HandleFunc("POST /call-alert-stops", callAlertStops.Stop)
		// The Call alerts tab (migration 0326): csm-notification-service
		// reports every case and incident chain change; the people who may
		// stop calls read them.
		callAlertChains := handler.NewCallAlertChainHandler(service.NewCallAlertChainService(
			repository.NewPagingChainRepository(db), repository.NewCallAlertChainRepository(db), accessSvc,
			cfg.AuthAdminRoles))
		mux.HandleFunc("PUT /call-alert-chains/{chainId}", serviceOnly(accessSvc, callAlertChains.Put))
		mux.HandleFunc("GET /call-alert-chains", callAlertChains.List)
	}
	if smeGitIssueAlertHandler != nil {
		// The Alert Settings SME tab. Internal staff read it; an SME rota
		// admin, the CS head or a portal admin changes it (the service checks).
		mux.HandleFunc("GET /team-schedule/sme-git-issue-alerts", smeGitIssueAlertHandler.Get)
		mux.HandleFunc("PUT /team-schedule/sme-git-issue-alerts/settings", smeGitIssueAlertHandler.UpdateSettings)
		mux.HandleFunc("PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}", smeGitIssueAlertHandler.SetLead)
		mux.HandleFunc("DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}", smeGitIssueAlertHandler.RemoveLead)
		mux.HandleFunc("POST /team-schedule/sme-git-issue-alerts/teams", smeGitIssueAlertHandler.CreateTeam)
		mux.HandleFunc("PATCH /team-schedule/sme-git-issue-alerts/teams/{teamKey}", smeGitIssueAlertHandler.UpdateTeam)
		mux.HandleFunc("PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}", smeGitIssueAlertHandler.AddMember)
		mux.HandleFunc("DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}", smeGitIssueAlertHandler.RemoveMember)
	}
	if smeGitIssueStatusHandler != nil {
		// csm-notification-service's stop check for the P0 Git issue calls.
		mux.HandleFunc("GET /sme-git-issues/status", serviceOnly(accessSvc, smeGitIssueStatusHandler.Get))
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
	if abtAlertRuleHandler != nil {
		// ABT case alert spaces. The service checks the caller on every route;
		// only the runtime read returns webhook URLs, to a service client.
		mux.HandleFunc("GET /team-schedule/abt-alerts/rules", abtAlertRuleHandler.ListRules)
		mux.HandleFunc("POST /team-schedule/abt-alerts/rules", abtAlertRuleHandler.CreateRule)
		mux.HandleFunc("PATCH /team-schedule/abt-alerts/rules/{ruleId}", abtAlertRuleHandler.UpdateRule)
		mux.HandleFunc("DELETE /team-schedule/abt-alerts/rules/{ruleId}", abtAlertRuleHandler.DeleteRule)
		mux.HandleFunc("POST /team-schedule/abt-alerts/rules/{ruleId}/test", abtAlertRuleHandler.SendTestCard)
		mux.HandleFunc("GET /team-schedule/abt-alerts/runtime", abtAlertRuleHandler.GetRuntime)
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
}
