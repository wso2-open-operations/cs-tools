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

// registerAnnouncementRoutes registers the portal banner,
// announcement request and announcement registry routes.
func registerAnnouncementRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db                         = d.db
		accessSvc                  = d.accessSvc
		announcementRequestHandler = d.announcementRequestHandler
		approvalRequestHandler     = d.approvalRequestHandler
		portalBannerHandler        = d.portalBannerHandler
	)

	if portalBannerHandler != nil {
		// Banners. GET /banners is the customer portal and always returns that
		// audience. The CSM read is internal. Manage and writes check the admin role.
		mux.HandleFunc("GET /banners", portalBannerHandler.ListCustomerBanners)
		mux.HandleFunc("GET /portal-banners", portalBannerHandler.ListCSMBanners)
		mux.HandleFunc("GET /portal-banners/manage", portalBannerHandler.ListAdminBanners)
		mux.HandleFunc("POST /portal-banners", portalBannerHandler.CreateBanner)
		mux.HandleFunc("PUT /portal-banners/{id}", portalBannerHandler.UpdateBanner)
	}
	if announcementRequestHandler != nil {
		// Internal callers only: announcement requests are staff workflow data with
		// no customer-portal caller.
		mux.HandleFunc("POST /announcement-requests", internalOnly(accessSvc, announcementRequestHandler.CreateAnnouncementRequest))
		mux.HandleFunc("GET /announcement-requests/{id}", internalOnly(accessSvc, announcementRequestHandler.GetAnnouncementRequest))
		mux.HandleFunc("POST /announcement-requests/search", internalOnly(accessSvc, announcementRequestHandler.SearchAnnouncementRequests))
		mux.HandleFunc("PATCH /announcement-requests/{id}", internalOnly(accessSvc, announcementRequestHandler.UpdateAnnouncementRequest))
		mux.HandleFunc("POST /announcement-requests/{id}/dry-run", internalOnly(accessSvc, announcementRequestHandler.RecordAnnouncementRequestDryRun))
		mux.HandleFunc("POST /announcement-requests/{id}/submit", internalOnly(accessSvc, announcementRequestHandler.SubmitAnnouncementRequest))
		mux.HandleFunc("POST /announcement-requests/{id}/approve", internalOnly(accessSvc, announcementRequestHandler.ApproveAnnouncementRequest))
		mux.HandleFunc("POST /announcement-requests/{id}/schedule", internalOnly(accessSvc, announcementRequestHandler.ScheduleAnnouncementRequest))
		mux.HandleFunc("POST /announcement-requests/{id}/auto-publish", internalOnly(accessSvc, announcementRequestHandler.AutoPublishAnnouncementRequest))
		mux.HandleFunc("POST /announcement-requests/{id}/publish", internalOnly(accessSvc, announcementRequestHandler.PublishAnnouncementRequest))
		mux.HandleFunc("POST /announcement-requests/{id}/publish-claim", internalOnly(accessSvc, announcementRequestHandler.ClaimAnnouncementRequestPublish))
		mux.HandleFunc("DELETE /announcement-requests/{id}/publish-claim", internalOnly(accessSvc, announcementRequestHandler.ReleaseAnnouncementRequestPublish))
		mux.HandleFunc("POST /announcement-requests/{id}/updates", internalOnly(accessSvc, announcementRequestHandler.CreateAnnouncementRequestUpdate))
		mux.HandleFunc("POST /announcement-requests/{id}/updates/{updateId}/post-claim", internalOnly(accessSvc, announcementRequestHandler.ClaimAnnouncementRequestUpdatePost))
		mux.HandleFunc("DELETE /announcement-requests/{id}/updates/{updateId}/post-claim", internalOnly(accessSvc, announcementRequestHandler.ReleaseAnnouncementRequestUpdatePost))
		mux.HandleFunc("POST /announcement-requests/{id}/updates/{updateId}/deliveries", internalOnly(accessSvc, announcementRequestHandler.RecordAnnouncementRequestUpdateDeliveries))
		mux.HandleFunc("POST /announcement-requests/{id}/updates/{updateId}/posted", internalOnly(accessSvc, announcementRequestHandler.MarkAnnouncementRequestUpdatePosted))
		mux.HandleFunc("GET /announcement-requests/{id}/updates", internalOnly(accessSvc, announcementRequestHandler.ListAnnouncementRequestUpdates))
		mux.HandleFunc("POST /announcement-requests/{id}/deliveries", internalOnly(accessSvc, announcementRequestHandler.RecordAnnouncementRequestDeliveries))
		mux.HandleFunc("GET /announcement-requests/{id}/deliveries", internalOnly(accessSvc, announcementRequestHandler.ListAnnouncementRequestDeliveries))
	}
	if approvalRequestHandler != nil {
		// Requests to approve a banner or an announcement before it goes out.
		// Only the CSM portal backend acting for a signed-in person is accepted;
		// the approver-or-admin check is that backend's route gate.
		mux.HandleFunc("POST /approval-requests", approvalRequestHandler.CreateApprovalRequest)
		mux.HandleFunc("POST /approval-requests/search", approvalRequestHandler.SearchApprovalRequests)
		mux.HandleFunc("GET /approval-requests/{id}", approvalRequestHandler.GetApprovalRequest)
		mux.HandleFunc("POST /approval-requests/{id}/approve", approvalRequestHandler.ApproveApprovalRequest)
		mux.HandleFunc("POST /approval-requests/{id}/reject", approvalRequestHandler.RejectApprovalRequest)
		mux.HandleFunc("POST /approval-requests/{id}/cancel", approvalRequestHandler.CancelApprovalRequest)
	}
	// One-shot read of every announcement case for the CSM announcement
	// registry (it groups the whole set, so paging 50 at a time through
	// /cases/search was ~100 slow queries). Postgres-backed case data only;
	// where this route is absent the registry falls back to paging
	// /cases/search. Internal callers only.
	announcementRegistryHandler := handler.NewAnnouncementRegistryHandler(
		service.NewAnnouncementRegistryService(repository.NewAnnouncementRegistryRepository(repository.NewScoped(db)), accessSvc))
	mux.HandleFunc("POST /announcements/registry/cases", internalOnly(accessSvc, announcementRegistryHandler.SearchRegistryCases))
	// The registry list itself: the same announcements grouped into
	// batches, ordered and paged in SQL, so no row cap applies. Replaces
	// the one-shot read above for the registry list. Internal callers only.
	mux.HandleFunc("POST /announcements/registry/rows", internalOnly(accessSvc, announcementRegistryHandler.SearchRegistryRows))
}
