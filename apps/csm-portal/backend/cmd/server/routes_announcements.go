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

// registerAnnouncementRoutes registers the announcement and announcement request
// routes.
func registerAnnouncementRoutes(
	route routeFunc,
	routeAll routeAllFunc,
	announcementHandler *handler.AnnouncementHandler,
	announcementRequestHandler *handler.AnnouncementRequestHandler,
	announcementRegistryHandler *handler.AnnouncementRegistryHandler,
) {
	route("POST /announcements/audience/search", handler.PermView, announcementHandler.SearchCustomerAnnouncementAudience)
	route("GET /announcements/audience/excluded-project-keys", handler.PermView, announcementHandler.GetExcludedProjectKeys)
	routeAll("POST /announcement-requests", announcementRequestHandler.CreateAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	route("GET /announcement-requests/{id}", handler.PermView, announcementRequestHandler.GetAnnouncementRequest)
	// The request list (drafts and requests awaiting approval) is the creators'
	// workspace, so unlike the single-request reads below it needs both
	// PermWrite and PermCreateAnnouncement. GET /announcement-requests/{id} and
	// its updates/deliveries stay PermView: a published announcement in the main
	// list opens the same request dialog for its "delivered to" summary.
	routeAll("POST /announcement-requests/search", announcementRequestHandler.SearchAnnouncementRequests, handler.PermWrite, handler.PermCreateAnnouncement)
	route("POST /announcements/registry/search", handler.PermView, announcementRegistryHandler.SearchAnnouncementRegistry)
	routeAll("PATCH /announcement-requests/{id}", announcementRequestHandler.UpdateAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/dry-run", announcementRequestHandler.RecordAnnouncementRequestDryRun, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/submit", announcementRequestHandler.SubmitAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	// Approve stays PermWrite alone: it only records a decision taken over email,
	// and may be recorded by someone other than the creator -- see
	// PermCreateAnnouncement. Every other write on this workflow needs BOTH
	// PermWrite and PermCreateAnnouncement (announcement_creator or admin).
	route("POST /announcement-requests/{id}/approve", handler.PermWrite, announcementRequestHandler.ApproveAnnouncementRequest)
	routeAll("POST /announcement-requests/{id}/schedule", announcementRequestHandler.ScheduleAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/publish", announcementRequestHandler.PublishAnnouncementRequest, handler.PermWrite, handler.PermCreateAnnouncement)
	routeAll("POST /announcement-requests/{id}/updates", announcementRequestHandler.CreateAnnouncementRequestUpdate, handler.PermWrite, handler.PermCreateAnnouncement)
	route("GET /announcement-requests/{id}/updates", handler.PermView, announcementRequestHandler.ListAnnouncementRequestUpdates)
	routeAll("POST /announcement-requests/{id}/deliveries", announcementRequestHandler.RecordAnnouncementRequestDeliveries, handler.PermWrite, handler.PermCreateAnnouncement)
	route("GET /announcement-requests/{id}/deliveries", handler.PermView, announcementRequestHandler.ListAnnouncementRequestDeliveries)
}
