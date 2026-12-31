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
)

// registerCaseRoutes registers the case routes: pending verifications,
// auto-closure, cases and their comments, feedback, tags, log collection,
// call requests, GitHub issues, escalations and tasks.
func registerCaseRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc                   = d.accessSvc
		pendingVerificationHandler  = d.pendingVerificationHandler
		caseEscalationAccessHandler = d.caseEscalationAccessHandler
		caseGitIssueRecordHandler   = d.caseGitIssueRecordHandler
		caseHandler                 = d.caseHandler
		guardCaseID                 = d.guardCaseID
		callRequestHandler          = d.callRequestHandler
		caseGithubIssueHandler      = d.caseGithubIssueHandler
		escalationHandler           = d.escalationHandler
		caseEscalationHandler       = d.caseEscalationHandler
		autoclosureHandler          = d.autoclosureHandler
		logCollectionHandler        = d.logCollectionHandler
		feedbackHandler             = d.feedbackHandler
		taskHandler                 = d.taskHandler
	)

	if pendingVerificationHandler != nil {
		mux.HandleFunc("POST /pending-verifications", pendingVerificationHandler.CreatePendingVerification)
		mux.HandleFunc("POST /pending-verifications/search", pendingVerificationHandler.SearchPendingVerifications)
		mux.HandleFunc("PATCH /pending-verifications/{id}", pendingVerificationHandler.VerifyPendingVerification)
	}

	{
		mux.HandleFunc("POST /autoclosure/candidates", internalOnly(accessSvc, autoclosureHandler.FindCandidates))
		mux.HandleFunc("POST /autoclosure/cases/{id}/advance", internalOnly(accessSvc, autoclosureHandler.Advance))
	}

	if caseGitIssueRecordHandler != nil {
		// Recording a Git issue filed from a case: the engineer's own token,
		// forwarded by the CSM portal backend (the service checks).
		mux.HandleFunc("POST /cases/{caseId}/github-issue-records", caseGitIssueRecordHandler.Record)
	}

	// Not wrapped: GetCaseByID itself answers only the case-like types (404 otherwise).
	mux.HandleFunc("GET /cases/{id}", caseHandler.GetCase)
	mux.HandleFunc("PATCH /cases/{id}", guardCaseID(caseHandler.PatchCase))
	mux.HandleFunc("POST /cases", caseHandler.CreateCase)
	mux.HandleFunc("POST /cases/search", caseHandler.SearchCases)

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

	mux.HandleFunc("POST /call-requests", callRequestHandler.CreateCallRequest)
	mux.HandleFunc("POST /call-requests/search", callRequestHandler.SearchCallRequests)
	mux.HandleFunc("POST /call-requests/search-all", callRequestHandler.SearchAllCallRequests)
	mux.HandleFunc("PATCH /call-requests/{id}", callRequestHandler.PatchCallRequest)

	if caseGithubIssueHandler != nil {
		mux.HandleFunc("POST /cases/{id}/github-issues", guardCaseID(caseGithubIssueHandler.CreateCaseGithubIssue))
	}

	mux.HandleFunc("GET /cases/{id}/escalations", guardCaseID(caseEscalationHandler.SearchCaseEscalations))
	mux.HandleFunc("POST /cases/{id}/escalations", guardCaseID(caseEscalationHandler.CreateCaseEscalation))

	if caseEscalationAccessHandler != nil {
		// Who may de-escalate any case besides the case's team leads. The
		// service requires a CSM admin's user token for all three.
		mux.HandleFunc("GET /case-escalation-access/deescalators", caseEscalationAccessHandler.ListDeescalators)
		mux.HandleFunc("PUT /case-escalation-access/deescalators/{userId}", caseEscalationAccessHandler.GrantDeescalator)
		mux.HandleFunc("DELETE /case-escalation-access/deescalators/{userId}", caseEscalationAccessHandler.RevokeDeescalator)
	}

	mux.HandleFunc("POST /escalations/search", escalationHandler.SearchEscalations)
	mux.HandleFunc("POST /escalations", escalationHandler.CreateEscalation)

	// Registered unconditionally; tasks are served by
	// service.NewUnavailableTaskService, which answers 503 (see above).
	mux.HandleFunc("POST /cases/{id}/tasks/search", guardCaseID(taskHandler.SearchCaseTasks))
	mux.HandleFunc("POST /tasks/search", taskHandler.SearchTasks)
	mux.HandleFunc("GET /tasks/{id}", taskHandler.GetTask)
	mux.HandleFunc("POST /cases/{id}/tasks", guardCaseID(taskHandler.CreateCaseTask))
	mux.HandleFunc("PATCH /tasks/{id}", taskHandler.UpdateTask)
}
