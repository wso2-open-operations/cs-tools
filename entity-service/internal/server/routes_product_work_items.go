// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
	"log/slog"
	"net/http"
)

// registerProductWorkItemRoutes registers the git internals (product
// discussion) routes. None are registered unless git internals is served.
func registerProductWorkItemRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db                  = d.db
		cfg                 = d.cfg
		accessSvc           = d.accessSvc
		activeCaseSvc       = d.activeCaseSvc
		gitInternalsSLA     = d.gitInternalsSLA
		gitInternalsTagRule = d.gitInternalsTagRule
	)

	// Git internals (GIT_INTERNALS_ENABLED): files a case's GitHub issue through the
	// engineering entity and registers its internal counterpart, a product discussion.
	// Off by default; the route is not registered at all unless the gate, the
	// engineering entity base URL and a Postgres-served case database are all there.
	// internalOnly: a product discussion is WSO2-internal. It is a sibling of the route
	// above, which is untouched.
	if cfg.GitInternalsServed(db != nil) {
		engineeringClient := engineeringentity.New(cfg.EngineeringEntityBaseURL, engineeringentity.ClientCredentialsConfig{
			TokenURL:     cfg.EngineeringEntityTokenURL,
			ClientID:     cfg.EngineeringEntityClientID,
			ClientSecret: cfg.EngineeringEntityClientSecret,
			Scopes:       cfg.EngineeringEntityScopes,
		})
		if !engineeringClient.AuthEnabled() {
			slog.Warn("git internals: ENGINEERING_ENTITY_TOKEN_URL, ENGINEERING_ENTITY_CLIENT_ID and ENGINEERING_ENTITY_CLIENT_SECRET are not set; calls to the engineering entity carry no Authorization header (fine for a local engineering entity, not for Choreo)")
		}
		// s_dip ("waiting on a product team") follows the case's linked product discussions;
		// it adds and removes the tag through the same case service.
		productCaseTagRule := gitInternalsTagRule
		productWorkItemSvc := service.WithProductWorkItemPortalBaseURL(service.WithProductWorkItemSLA(service.WithProductCaseTagRule(service.NewProductWorkItemService(
			engineeringClient,
			repository.NewProductWorkItemRepository(repository.NewScoped(db)),
			repository.NewProductRepoMappingRepository(db),
			activeCaseSvc, // the service POST /cases/{id}/comments and /tags use
			accessSvc), productCaseTagRule), gitInternalsSLA), cfg.CSMPortalBaseURL)
		productWorkItemHandler := handler.NewProductWorkItemHandler(productWorkItemSvc)
		mux.HandleFunc("POST /cases/{id}/product-work-items", internalOnly(accessSvc, productWorkItemHandler.CreateProductWorkItem))
		// Reads, manual link and unlink of product discussions (internal callers only).
		productDiscussionHandler := handler.NewProductDiscussionHandler(service.WithProductDiscussionLinkEffects(service.WithProductDiscussionPortalBaseURL(service.WithProductDiscussionSLA(service.WithProductDiscussionCaseTagRule(service.WithProductDiscussionBotLogins(service.NewProductDiscussionService(
			engineeringClient, repository.NewProductDiscussionRepository(repository.NewScoped(db)), accessSvc), cfg.GitInternalsBotLogins), productCaseTagRule), gitInternalsSLA), cfg.CSMPortalBaseURL),
			activeCaseSvc, repository.NewGitHubCommandRepository(repository.NewScoped(db))))
		mux.HandleFunc("GET /cases/{id}/product-work-items", internalOnly(accessSvc, productDiscussionHandler.ListCaseProductWorkItems))
		mux.HandleFunc("POST /cases/{id}/product-work-items/links", internalOnly(accessSvc, productDiscussionHandler.LinkProductWorkItem))
		mux.HandleFunc("DELETE /cases/{id}/product-work-items/{workItemId}/link", internalOnly(accessSvc, productDiscussionHandler.UnlinkProductWorkItem))
		mux.HandleFunc("GET /product-work-items/{id}", internalOnly(accessSvc, productDiscussionHandler.GetProductWorkItem))
		// Streams a GitHub image shown in a discussion (internal callers only).
		// The same content service backs both: its cache serves the asset check too.
		productDiscussionContentSvc := service.NewProductDiscussionContentService(
			engineeringClient, repository.NewProductDiscussionContentRepository(repository.NewScoped(db)), accessSvc, cfg.GitInternalsContentCacheTTL)
		mux.HandleFunc("GET /product-work-items/{id}/content", internalOnly(accessSvc, handler.NewProductDiscussionContentHandler(productDiscussionContentSvc).GetProductWorkItemContent))
		productDiscussionAssetHandler := handler.NewProductDiscussionAssetHandler(service.NewProductDiscussionAssetServiceWithContent(
			engineeringClient, repository.NewProductDiscussionRepository(repository.NewScoped(db)), accessSvc, productDiscussionContentSvc))
		mux.HandleFunc("GET /product-work-items/{id}/github-assets", internalOnly(accessSvc, productDiscussionAssetHandler.GetGitHubAsset))
		mux.HandleFunc("POST /product-work-items/search", internalOnly(accessSvc, productDiscussionHandler.SearchProductWorkItems))
		// Write-back: queued for GitHub (202); the worker started in cmd/api delivers.
		productDiscussionWriteHandler := handler.NewProductDiscussionWriteHandler(service.NewProductDiscussionWriteService(
			repository.NewGitHubCommandRepository(repository.NewScoped(db)), accessSvc))
		// Dashboard and reports for leads (phase 4): internal callers only, read-only.
		// "/product-work-items/dashboard" is a literal, so it wins over "/product-work-items/{id}".
		productDashboardHandler := handler.NewProductDiscussionDashboardHandler(service.NewProductDiscussionDashboardService(
			repository.NewProductDiscussionDashboardRepository(repository.NewScoped(db)), nil))
		mux.HandleFunc("GET /product-work-items/dashboard", internalOnly(accessSvc, productDashboardHandler.GetDashboard))
		mux.HandleFunc("GET /reports/product-discussions", internalOnly(accessSvc, productDashboardHandler.GetReport))
		mux.HandleFunc("GET /reports/product-discussions/recipients", internalOnly(accessSvc, productDashboardHandler.GetRecipients))
		// Product-lead dashboard: three internal reads and the scheduler's daily snapshot. The
		// literals win over "/product-work-items/{id}" like "/product-work-items/dashboard".
		productLeadHandler := handler.NewProductLeadDashboardHandler(service.NewProductLeadDashboardService(
			repository.NewProductDiscussionDashboardRepository(repository.NewScoped(db)),
			repository.NewProductLeadDashboardRepository(repository.NewScoped(db)), nil, cfg.GitInternalsLeadDashboardCacheTTL))
		mux.HandleFunc("GET /product-work-items/lead-dashboard", internalOnly(accessSvc, productLeadHandler.GetOverview))
		mux.HandleFunc("GET /product-work-items/lead-dashboard/timeseries", internalOnly(accessSvc, productLeadHandler.GetTimeseries))
		mux.HandleFunc("GET /product-work-items/lead-dashboard/items", internalOnly(accessSvc, productLeadHandler.GetItems))
		mux.HandleFunc("POST /product-work-items/sla-snapshots", serviceOnly(accessSvc, productLeadHandler.WriteSnapshot))
		mux.HandleFunc("POST /product-work-items/{id}/comments", internalOnly(accessSvc, productDiscussionWriteHandler.AddComment))
		mux.HandleFunc("POST /product-work-items/{id}/board-status", internalOnly(accessSvc, productDiscussionWriteHandler.SetBoardStatus))
		mux.HandleFunc("POST /product-work-items/{id}/close", internalOnly(accessSvc, productDiscussionWriteHandler.CloseProductWorkItem))
		mux.HandleFunc("POST /product-work-items/{id}/commands/{commandId}/retry", internalOnly(accessSvc, productDiscussionWriteHandler.RetryCommand))
		// Reconciliation and backfill: an internal service credential only (the daily
		// scheduled task, an operator's service client); a user token is refused,
		// since each call writes to every linked issue or creates work items.
		productDiscussionSyncHandler := handler.NewProductDiscussionSyncHandler(service.WithProductCreationRecovery(service.WithWorkItemSLA(service.NewProductDiscussionSyncService(
			engineeringClient, repository.NewProductDiscussionReconcileRepository(repository.NewScoped(db)), cfg.GitInternalsBotLogins),
			gitInternalsSLA, gitInternalsTagRule), service.AsProductCreationRecovery(productWorkItemSvc)))
		mux.HandleFunc("POST /product-work-items/reconcile", serviceOnly(accessSvc, productDiscussionSyncHandler.Reconcile))
		mux.HandleFunc("POST /product-work-items/backfill", serviceOnly(accessSvc, productDiscussionSyncHandler.Backfill))
		// Asks GitHub to deliver again the failed webhook deliveries about product
		// discussions (GIT_INTERNALS_WEBHOOK_HOOKS; "not_configured" while it is empty).
		productWebhookRedeliveryHandler := handler.NewProductWebhookRedeliveryHandler(service.NewProductWebhookRedeliveryService(
			engineeringClient, repository.NewProductWebhookRedeliveryRepository(repository.NewScoped(db)), cfg.WebhookHooks()))
		mux.HandleFunc("POST /product-work-items/webhook-redeliveries", serviceOnly(accessSvc, productWebhookRedeliveryHandler.Redeliver))
	}
}
