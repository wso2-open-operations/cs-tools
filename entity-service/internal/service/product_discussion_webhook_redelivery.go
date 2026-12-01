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

package service

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	// webhookRedeliveryWindow is how far back the deliveries of a hook are read.
	webhookRedeliveryWindow = 24 * time.Hour
	// webhookRedeliveryMaxAttempts is the redeliveries of one event after which it is
	// given up.
	webhookRedeliveryMaxAttempts = 3
	// webhookRedeliveryCap is the most redeliveries one call requests; the rest wait
	// for the next call.
	webhookRedeliveryCap = 200
	// webhookRedeliveryBudget bounds one whole call; the request middleware allows 60 s. When
	// it is used up the counts so far are answered.
	webhookRedeliveryBudget = 50 * time.Second
	// webhookRepositoryIDTTL is how long a resolved repository id is remembered.
	webhookRepositoryIDTTL = 24 * time.Hour
)

// ProductWebhookRedeliveryService asks GitHub to deliver again the webhook
// deliveries about product discussions that failed (GitHub does not retry a failed
// delivery by itself). Service credential only (the route's guard).
type ProductWebhookRedeliveryService interface {
	Redeliver(ctx context.Context) (domain.ProductWebhookRedeliveryResponse, error)
}

// webhookRedeliveryEngineering is what the engineering entity client provides.
type webhookRedeliveryEngineering interface {
	ListHookDeliveries(ctx context.Context, org string, hookID int64, since time.Time) (engineeringentity.HookDeliveries, error)
	RedeliverHookDelivery(ctx context.Context, org string, hookID int64, deliveryID string) error
	GetRepository(ctx context.Context, org, owner, repo string) (engineeringentity.Repository, error)
}

type cachedRepositoryID struct {
	id      int64
	expires time.Time
}

type productWebhookRedelivery struct {
	eng    webhookRedeliveryEngineering
	repo   repository.ProductWebhookRedeliveryRepository
	hooks  []config.WebhookHook
	now    func() time.Time // overridable in tests
	budget time.Duration    // overridable in tests

	mu     sync.Mutex
	repoID map[string]cachedRepositoryID // "owner/repo" (lower case) to its id; resolved ids only
}

// NewProductWebhookRedeliveryService constructs the service. hooks are the
// configured organisation webhooks (GIT_INTERNALS_WEBHOOK_HOOKS); none means the
// call answers "not_configured".
func NewProductWebhookRedeliveryService(eng webhookRedeliveryEngineering, repo repository.ProductWebhookRedeliveryRepository, hooks []config.WebhookHook) ProductWebhookRedeliveryService {
	return &productWebhookRedelivery{eng: eng, repo: repo, hooks: hooks, now: time.Now, budget: webhookRedeliveryBudget,
		repoID: map[string]cachedRepositoryID{}}
}

// webhookRedeliveryEvent reports the events the product discussion branch handles.
func webhookRedeliveryEvent(event string) bool {
	switch event {
	case "issues", "issue_comment", "projects_v2_item":
		return true
	}
	return false
}

// productRepositoryIDs resolves the GitHub ids of the product repositories under org: every
// distinct (owner, repository) of product_repo_mapping whose owner is org, asked of the
// engineering entity once per 24 hours (a failure is not remembered). A repository that cannot be
// resolved (including one the engineering entity reports as not existing on GitHub: a mapping
// that points nowhere) is logged and left out; its "owner/repo" (lower case) is returned in
// unresolved. limited is true when the engineering entity rate limited the resolution, which then
// stopped.
func (s *productWebhookRedelivery) productRepositoryIDs(ctx context.Context, org string, repos []repository.MappedProductRepo) (ids map[int64]bool, unresolved []string, limited bool) {
	ids = map[int64]bool{}
	for _, r := range repos {
		if !strings.EqualFold(r.Owner, strings.TrimSpace(org)) {
			continue
		}
		if ctx.Err() != nil {
			return ids, unresolved, false
		}
		key := strings.ToLower(r.Owner + "/" + r.Repository)
		s.mu.Lock()
		c, ok := s.repoID[key]
		s.mu.Unlock()
		if ok && s.now().Before(c.expires) {
			ids[c.id] = true
			continue
		}
		got, err := s.eng.GetRepository(ctx, r.Owner, r.Owner, r.Repository)
		if err != nil {
			if ctx.Err() != nil {
				return ids, unresolved, false
			}
			if _, rl := rateLimited(err); rl {
				slog.WarnContext(ctx, "webhook redelivery: the engineering entity is rate limiting; stopping", "org", org)
				return ids, unresolved, true
			}
			slog.WarnContext(ctx, "webhook redelivery: a product repository's id could not be resolved; its deliveries are left alone this call",
				"repo", key, "err", err)
			unresolved = append(unresolved, key)
			continue
		}
		s.mu.Lock()
		s.repoID[key] = cachedRepositoryID{id: got.ID, expires: s.now().Add(webhookRepositoryIDTTL)}
		s.mu.Unlock()
		ids[got.ID] = true
	}
	return ids, unresolved, false
}

// Redeliver implements ProductWebhookRedeliveryService. For each configured hook it
// reads the deliveries of the last 24 hours, groups the attempts of one event by
// guid, and for each guid whose newest attempt failed (status outside 200-299) and
// that concerns a product repository (or is a project item, which carries no
// repository) asks GitHub to redeliver that attempt, at most 3 times per event and
// 200 per call. A product repository is one of product_repo_mapping, its id resolved through
// the engineering entity. Deliveries of other repositories (the customer repository sync)
// are left alone. The whole call has webhookRedeliveryBudget; what is not reached waits for
// the next call. Only ids, events and status codes are logged.
func (s *productWebhookRedelivery) Redeliver(ctx context.Context) (domain.ProductWebhookRedeliveryResponse, error) {
	var resp domain.ProductWebhookRedeliveryResponse
	if len(s.hooks) == 0 {
		resp.NotConfigured = true
		return resp, nil
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, s.budget)
	defer cancel()
	release, ok, err := s.repo.TryRedeliveryLock(ctx)
	if err != nil {
		return resp, err
	}
	if !ok {
		return resp, &apierror.ConflictError{Msg: "another webhook redelivery call is running; call again shortly.", Code: apierror.CodeRedeliveryInProgress}
	}
	defer release()
	repos, err := s.repo.ListProductRepositories(ctx)
	if err != nil {
		if ctx.Err() != nil && parent.Err() == nil {
			return resp, nil // the call's own budget ran out
		}
		return resp, err
	}
	since := s.now().Add(-webhookRedeliveryWindow)
	unresolvedCounted := map[string]bool{} // a repository is one failure per call, however many hooks share its org
	for _, h := range s.hooks {
		if ctx.Err() != nil {
			break
		}
		if s.redeliverHook(ctx, h, since, repos, unresolvedCounted, &resp) {
			break
		}
	}
	if resp.GivenUp > 0 {
		slog.WarnContext(parent, "webhook redelivery: events already redelivered the most times were left alone",
			"givenUp", resp.GivenUp, "maxRedeliveries", webhookRedeliveryMaxAttempts)
	}
	if ctx.Err() != nil && parent.Err() == nil {
		slog.WarnContext(parent, "webhook redelivery: the call's time budget ran out; answering the counts so far",
			"checked", resp.Checked, "redelivered", resp.Redelivered)
	}
	return resp, nil
}

// redeliverHook works one hook; stop is true after an engineering 429.
func (s *productWebhookRedelivery) redeliverHook(ctx context.Context, h config.WebhookHook, since time.Time, repos []repository.MappedProductRepo, unresolvedCounted map[string]bool, resp *domain.ProductWebhookRedeliveryResponse) (stop bool) {
	list, err := s.eng.ListHookDeliveries(ctx, h.Org, h.HookID, since)
	if err != nil {
		if ctx.Err() != nil {
			return true
		}
		if _, limited := rateLimited(err); limited {
			slog.WarnContext(ctx, "webhook redelivery: the engineering entity is rate limiting; stopping", "org", h.Org, "hookId", h.HookID)
			return true
		}
		slog.WarnContext(ctx, "webhook redelivery: listing a hook's deliveries failed", "org", h.Org, "hookId", h.HookID, "err", err)
		resp.Failed++
		return false
	}
	if list.Truncated {
		slog.WarnContext(ctx, "webhook redelivery: the delivery listing was truncated; working with what was returned",
			"org", h.Org, "hookId", h.HookID, "since", since.UTC().Format(time.RFC3339))
	}
	allowed, unresolved, limited := s.productRepositoryIDs(ctx, h.Org, repos)
	// A mapped repository whose id cannot be resolved is a failure (the scheduled task
	// alerts on it); the other repositories are still processed.
	for _, key := range unresolved {
		if !unresolvedCounted[key] {
			unresolvedCounted[key] = true
			resp.Failed++
		}
	}
	if limited {
		return true
	}
	// Group the attempts by guid, keeping the order the guids first appear in.
	var order []string
	byGUID := map[string][]engineeringentity.HookDelivery{}
	for _, d := range list.Deliveries {
		if _, seen := byGUID[d.GUID]; !seen {
			order = append(order, d.GUID)
		}
		byGUID[d.GUID] = append(byGUID[d.GUID], d)
	}
	for _, guid := range order {
		if ctx.Err() != nil {
			return true
		}
		attempts := byGUID[guid]
		resp.Checked++
		newest := attempts[0]
		redeliveries := 0
		for _, a := range attempts {
			if a.DeliveredAt.After(newest.DeliveredAt) {
				newest = a
			}
			if a.Redelivery {
				redeliveries++
			}
		}
		if newest.StatusCode >= 200 && newest.StatusCode <= 299 {
			continue // delivered
		}
		if !webhookRedeliveryEvent(newest.Event) {
			resp.Skipped++
			continue
		}
		if newest.Event != "projects_v2_item" && (newest.RepositoryID == nil || !allowed[*newest.RepositoryID]) {
			resp.Skipped++
			continue
		}
		if redeliveries >= webhookRedeliveryMaxAttempts {
			resp.GivenUp++
			continue
		}
		if resp.Redelivered >= webhookRedeliveryCap {
			resp.Skipped++
			continue
		}
		if err := s.eng.RedeliverHookDelivery(ctx, h.Org, h.HookID, newest.ID); err != nil {
			if ctx.Err() != nil {
				return true
			}
			if _, limited := rateLimited(err); limited {
				slog.WarnContext(ctx, "webhook redelivery: the engineering entity is rate limiting; stopping", "org", h.Org, "hookId", h.HookID)
				return true
			}
			slog.WarnContext(ctx, "webhook redelivery: requesting a redelivery failed",
				"org", h.Org, "hookId", h.HookID, "deliveryId", newest.ID, "event", newest.Event, "statusCode", newest.StatusCode, "err", err)
			resp.Failed++
			continue
		}
		resp.Redelivered++
	}
	return false
}
