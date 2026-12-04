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
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// productDiscussionFollowUpDrainTimeout bounds how long shutdown waits for the webhook path's
// in-flight follow-ups; what is still running then is left to the hourly reconciliation.
const productDiscussionFollowUpDrainTimeout = 10 * time.Second

// newGithubDeliveryService is the service behind POST /github/deliveries.
//
// With git internals off (or no database, or the ServiceNow data source: the same
// conditions as its other routes) it returns inner untouched, nil included, so
// the route exists exactly when it did before and runs exactly the code it ran.
// With it on, product discussion deliveries are taken first; inner (nil when the
// customer repository sync is off) still gets everything else, so the old path
// runs only when its own gate is on.
func newGithubDeliveryService(cfg *config.Config, db *pgxpool.Pool, inner service.GithubSyncService, opts ...func(*service.ProductDiscussionDeliveries)) service.GithubSyncService {
	if !cfg.GitInternalsServed(db != nil) {
		return inner
	}
	if len(cfg.GitInternalsBotLogins) == 0 {
		slog.Warn("git internals: GIT_INTERNALS_BOT_LOGINS is empty; a comment the engineering entity's own GitHub account writes directly on GitHub (not through the portal) would count as the product team's first reply until it lists the account(s) the engineering entity writes as")
	}
	front := service.NewProductDiscussionDeliveries(
		repository.NewProductDiscussionSyncRepository(repository.NewScoped(db)), cfg.GitInternalsBotLogins)
	for _, o := range opts {
		o(front)
	}
	return service.WithProductDiscussionDeliveries(inner, front)
}

// withDeliveryTrigger puts trigger (the SME P0 call; nil when it is off) in front
// of the delivery service, so it sees every delivery before the product discussion
// front or the customer sync does: the sync skips unmapped repositories and our own
// account's issues, and the front takes the linked ones.
func withDeliveryTrigger(svc service.GithubSyncService, trigger func(service.GithubSyncService) service.GithubSyncService) service.GithubSyncService {
	if svc == nil || trigger == nil {
		return svc
	}
	return trigger(svc)
}
