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
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// registerCaseRoutes registers the case routes: a case and its comments, activities,
// escalations, call requests and tags, the case searches and aggregates, and
// the generic comment edit and delete.
func registerCaseRoutes(route routeFunc, caseHandler *handler.CaseHandler, commentHandler *handler.CommentHandler) {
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
	route("POST /cases/{id}/call-requests", handler.PermWrite, caseHandler.CreateCallRequest)
	route("POST /cases/{id}/call-requests/search", handler.PermView, caseHandler.SearchCallRequests)
	route("POST /call-requests/search", handler.PermView, caseHandler.SearchAllCallRequests)
	route("PATCH /cases/{caseId}/call-requests/{callRequestId}", handler.PermWrite, caseHandler.PatchCallRequest)
	route("POST /cases/{id}/github-issues", handler.PermWrite, caseHandler.CreateCaseGithubIssue)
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
}

// registerAttachmentRoutes registers the stored attachment routes.
func registerAttachmentRoutes(
	route routeFunc,
	storedAttachmentHandler *handler.StoredAttachmentHandler,
	blobAttachmentHandler *handler.BlobAttachmentHandler,
) {
	// Stored attachments, forwarded to the entity service, which owns every
	// access decision and holds the files in Azure Blob Storage. This backend holds
	// no storage credential: it forwards an upload's chunks and streams a download
	// or a comment's inline image back (so those are PermDownloadAttachment);
	// upload, confirm and delete are PermWrite.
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
}

// registerProductWorkItemRoutes registers the product work item routes, only when
// gitInternalsOn is set.
func registerProductWorkItemRoutes(
	route routeFunc,
	gitInternalsOn bool,
	customerEntityClient *entity.CustomerEntityClient,
	accessGuard *handler.AccessGuard,
) {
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
}

// registerSLARoutes registers the SLA engine admin routes and the SLA record reads.
func registerSLARoutes(
	route routeFunc,
	slaEngineHandler *handler.SLAEngineHandler,
	taskSlaHandler *handler.TaskSlaHandler,
) {
	route("GET /sla-status/manage", handler.PermAdmin, slaEngineHandler.SearchActiveSLAStatusesManage)
	route("POST /sla-engine/recalculate", handler.PermAdmin, slaEngineHandler.RequestRecalculation)
	route("POST /cases/{id}/sla/recalculate", handler.PermAdmin, slaEngineHandler.RecalculateCasePauseTotals)
	route("POST /slas/search", handler.PermView, taskSlaHandler.SearchTaskSlas)
	route("GET /slas/{id}", handler.PermView, taskSlaHandler.GetTaskSla)
}

// registerTimeCardRoutes registers the time card routes.
func registerTimeCardRoutes(route routeFunc, timeCardHandler *handler.TimeCardHandler) {
	route("POST /time-cards/search", handler.PermTimeCardsAndUpdates, timeCardHandler.SearchTimeCards)
	route("POST /time-cards/aggregate", handler.PermViewTimeCardTotals, timeCardHandler.AggregateTimeCards)
	route("POST /time-cards", handler.PermTimeCardsAndUpdates, timeCardHandler.CreateTimeCard)
	route("PATCH /time-cards/{id}", handler.PermTimeCardsAndUpdates, timeCardHandler.UpdateTimeCard)
	route("DELETE /time-cards/{id}", handler.PermTimeCardsAndUpdates, timeCardHandler.DeleteTimeCard)
}

// registerConversationRoutes registers the conversation reads.
func registerConversationRoutes(route routeFunc, conversationHandler *handler.ConversationHandler) {
	route("GET /conversations/{id}/messages", handler.PermView, conversationHandler.GetConversationMessages)
	route("POST /conversations/search", handler.PermView, conversationHandler.SearchConversations)
}

// registerTaskRoutes registers the task routes.
func registerTaskRoutes(route routeFunc, taskHandler *handler.TaskHandler) {
	route("POST /cases/{caseId}/tasks/search", handler.PermView, taskHandler.SearchCaseTasks)
	route("POST /tasks/search", handler.PermView, taskHandler.SearchTasks)
	route("GET /tasks/{id}", handler.PermView, taskHandler.GetTask)
	route("POST /cases/{caseId}/tasks", handler.PermWrite, taskHandler.CreateCaseTask)
	route("PATCH /tasks/{id}", handler.PermWrite, taskHandler.UpdateTask)
}
