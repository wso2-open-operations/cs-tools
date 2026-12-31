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

// registerAccountAndProjectRoutes registers the account and project routes,
// including account and project contacts and the data resync admin routes.
func registerAccountAndProjectRoutes(
	route routeFunc,
	accountHandler *handler.AccountHandler,
	salesforceResyncHandler *handler.SalesforceResyncHandler,
	internalAccountHandler *handler.InternalAccountHandler,
	projectHandler *handler.ProjectHandler,
	registryTokenHandler *handler.RegistryTokenHandler,
	customerEntityClient *entity.CustomerEntityClient,
) {
	route("GET /accounts/{id}", handler.PermViewSharedEntity, accountHandler.GetAccount)
	// Admin-only: CRE/SRE team is a temporary override of the legacy system's own
	// value (see AccountService.UpdateAccountTeams's doc comment) — no other
	// staff role should be able to set it. The same route carries the account's
	// AI tool setting (isAiUseEnabled), also admin-only here; entity-service
	// admits that field only from this backend.
	route("PATCH /accounts/{id}", handler.PermAdmin, accountHandler.UpdateAccountTeams)
	// Admin-only: compare one account's or project's Salesforce data with the
	// database, then overwrite the chosen components. Synchronous and slow
	// (up to about a minute); entity-service re-checks admin and serialises
	// per target.
	route("POST /salesforce/resync/preview", handler.PermAdmin, salesforceResyncHandler.Preview)
	route("POST /salesforce/resync/apply", handler.PermAdmin, salesforceResyncHandler.Apply)
	// Accounts and projects with no Salesforce record, and who may join them.
	route("POST /accounts", handler.PermAdmin, internalAccountHandler.CreateAccount)
	route("POST /accounts/{id}/projects", handler.PermAdmin, internalAccountHandler.CreateAccountProject)
	route("POST /projects/{id}/contacts", handler.PermAdmin, internalAccountHandler.InviteProjectContact)
	route("POST /projects/{id}/contacts/remove", handler.PermAdmin, internalAccountHandler.RemoveProjectContact)
	route("POST /projects/{id}/contacts/roles", handler.PermAdmin, internalAccountHandler.UpdateProjectContactRoles)
	route("POST /accounts/search", handler.PermViewSharedEntity, accountHandler.SearchAccounts)
	route("POST /accounts/{id}/contacts/search", handler.PermView, accountHandler.SearchAccountContacts)
	route("GET /projects/{id}", handler.PermViewSharedEntity, projectHandler.GetProject)
	route("GET /projects/{id}/metadata", handler.PermView, projectHandler.GetProjectMetadata)
	// Read-only list of a project's registry tokens, for staff who cannot hold
	// the project's admin contact role. PermView, the same floor as the project
	// metadata and onboarding-status reads; nothing here creates or revokes one.
	route("GET /projects/{id}/registry-tokens", handler.PermView, registryTokenHandler.GetProjectRegistryTokens)
	route("POST /projects/search", handler.PermViewSharedEntity, projectHandler.SearchProjects)
	route("POST /projects/aggregate", handler.PermViewSharedEntity, projectHandler.AggregateProjects)
	route("POST /projects/{id}/contacts/search", handler.PermViewSharedEntity, projectHandler.SearchProjectContacts)
	route("GET /projects/{id}/contacts/{contactId}", handler.PermView, projectHandler.GetProjectContact)
	// Customer-onboarding status per project contact — off by default (see
	// loadOnboardingStatusEnabled). When off the handler is not constructed
	// and the route is not registered, so the path 404s like any unknown one
	// and nothing else in this backend changes.
	if loadOnboardingStatusEnabled() {
		onboardingStepHandler := handler.NewOnboardingStepHandler(customerEntityClient)
		route("GET /projects/{id}/onboarding-steps", handler.PermView, onboardingStepHandler.GetProjectOnboardingSteps)
	}
	// PermUpdateProject, not PermWrite -- the route floor is deliberately
	// broader (includes onboarding_lead); UpdateProject itself requires
	// PermManageOnboarding for the onboarding fields and PermWrite for every
	// other field.
	route("PATCH /projects/{id}", handler.PermUpdateProject, projectHandler.UpdateProject)
}
