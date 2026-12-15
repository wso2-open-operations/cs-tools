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

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/middleware"
)

const (
	defaultProductsOffset = 0
	defaultProductsLimit  = 10

	// maxProductsLimit caps a caller's page size; maxProductsSearchQueryLen
	// caps the free-text query forwarded upstream, in characters (not bytes).
	maxProductsLimit          = 100
	maxProductsSearchQueryLen = 200

	// upstreamProductsPageSize is entity-service's maximum page size, and
	// maxUpstreamProductPages bounds the fetch loop to 2000 products, far
	// above the real catalogue (about 80). Hitting it is an error, never a
	// silent truncation.
	upstreamProductsPageSize = 500
	maxUpstreamProductPages  = 4

	// The unfiltered upstream catalogue is cached briefly per searchQuery.
	// Read-performance only: entity-service stays the source of truth.
	productCatalogueCacheTTL     = 45 * time.Second
	productCatalogueCacheMaxKeys = 32
	productCatalogueFetchTimeout = 30 * time.Second
)

// errProductCatalogueTooLarge means the catalogue outgrew the fetch bound.
var errProductCatalogueTooLarge = errors.New("product catalogue exceeds the upstream fetch bound")

// entityProductClient abstracts the entity-service product operations used by ProductHandler.
type entityProductClient interface {
	SearchProducts(ctx context.Context, req entity.SearchProductsRequest) (entity.SearchProductsResponse, error)
	SearchProductVersions(ctx context.Context, productID string, req entity.SearchProductVersionsRequest) (entity.SearchProductVersionsResponse, error)
}

// ProductHandler handles HTTP requests for product operations.
type ProductHandler struct {
	entity entityProductClient
	cache  *productCatalogueCache
}

// NewProductHandler creates a ProductHandler backed by the given entity client.
func NewProductHandler(entity entityProductClient) *ProductHandler {
	return &ProductHandler{entity: entity, cache: newProductCatalogueCache(time.Now)}
}

// GetProducts handles GET /products?class=&offset=&limit= (the old frontend's
// product-browsing call, kept for compatibility). entity-service has no GET
// /products route and no class filter, so the handler fetches the whole
// catalogue through listCustomerProducts, filters, and only then applies
// offset/limit, so a page is never short because of off-class rows and
// totalRecords/hasMore describe the filtered set. Customer-invisible classes
// (internal_app and anything outside software/service/product_model) are
// always excluded, with or without class.
func (h *ProductHandler) GetProducts(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	offset := defaultProductsOffset
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "offset must be a non-negative integer.")
			return
		}
		offset = n
	}
	limit := defaultProductsLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "limit must be a positive integer.")
			return
		}
		limit = n
	}
	if limit > maxProductsLimit {
		limit = maxProductsLimit
	}

	// GET keeps its lenient class handling: an unknown class yields an empty
	// page rather than a 400, as before. The visibility filter still applies.
	items, err := h.listCustomerProducts(r.Context(), r.URL.Query().Get("class"), "")
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchProducts failed", "userID", user.UserID, "err", summarizeErr(err))
		writeProductsListError(w, err, "Failed to retrieve products.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.PageProducts(items, offset, limit))
}

// SearchProducts handles POST /products/search. The body's class is only a
// hint that narrows the customer-visible set (software, service,
// product_model); an unrecognized value, internal_app included, is a 400.
// Customer-invisible products are removed from the full upstream result
// before searchQuery results are paginated, so no body content can surface them.
func (h *ProductHandler) SearchProducts(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.SearchProductsRequestBody
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.More() {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	offset, limit := defaultProductsOffset, defaultProductsLimit
	if req.Pagination != nil {
		if req.Pagination.Offset < 0 {
			writeError(w, http.StatusBadRequest, "offset must be a non-negative integer.")
			return
		}
		if req.Pagination.Limit < 0 || req.Pagination.Limit > maxProductsLimit {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 100.")
			return
		}
		offset = req.Pagination.Offset
		if req.Pagination.Limit > 0 {
			limit = req.Pagination.Limit
		}
	}
	// Surrounding whitespace is never part of a name match, and would also
	// split the cache key, so it is dropped before the length cap.
	req.SearchQuery = strings.TrimSpace(req.SearchQuery)
	if utf8.RuneCountInString(req.SearchQuery) > maxProductsSearchQueryLen {
		writeError(w, http.StatusBadRequest, "searchQuery is too long.")
		return
	}
	if !dto.ValidateRequestedProductClass(req.Class) {
		writeError(w, http.StatusBadRequest, "class must be one of product_model, software or service.")
		return
	}

	items, err := h.listCustomerProducts(r.Context(), req.Class, req.SearchQuery)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchProducts failed", "userID", user.UserID, "err", summarizeErr(err))
		writeProductsListError(w, err, "Failed to search products.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.PageProducts(items, offset, limit))
}

// writeProductsListError maps a catalogue-load failure: the fetch bound being
// hit is a server-side fault (500), anything else goes through mapUpstreamError.
func writeProductsListError(w http.ResponseWriter, err error, msg string) {
	if errors.Is(err, errProductCatalogueTooLarge) {
		writeError(w, http.StatusInternalServerError, msg)
		return
	}
	mapUpstreamError(w, err, msg)
}

// listCustomerProducts is the shared helper behind both routes. It reads the
// whole unfiltered catalogue (from the short-lived cache or entity-service),
// then, on every request, keeps only customer-visible products matching class.
// The visibility filter runs after the cache read and never touches the cached
// slice, so no request body can reach cached internal_app rows. Filtering
// must happen on the complete list, before the caller paginates.
func (h *ProductHandler) listCustomerProducts(ctx context.Context, class, searchQuery string) ([]dto.ProductSummary, error) {
	all, err := h.cache.get(ctx, searchQuery, h.fetchCatalogue)
	if err != nil {
		return nil, err
	}
	return dto.FilterCustomerVisibleProducts(all, class), nil
}

// fetchCatalogue reads every product matching searchQuery from entity-service
// in pages of upstreamProductsPageSize, failing if the bound is hit.
func (h *ProductHandler) fetchCatalogue(ctx context.Context, searchQuery string) ([]dto.ProductSummary, error) {
	var all []dto.ProductSummary
	offset := 0
	for page := 0; page < maxUpstreamProductPages; page++ {
		res, err := h.entity.SearchProducts(ctx, entity.SearchProductsRequest{
			Pagination:  entity.Pagination{Offset: offset, Limit: upstreamProductsPageSize},
			SearchQuery: searchQuery,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, dto.MapSearchProducts(res).Products...)
		offset += len(res.Products)
		if len(res.Products) == 0 || offset >= res.Total {
			return all, nil
		}
	}
	return nil, errProductCatalogueTooLarge
}

// productCatalogueCache holds the unfiltered catalogue per searchQuery for a
// short TTL, bounded to productCatalogueCacheMaxKeys, and collapses
// concurrent loads of one key into a single upstream fetch (a minimal
// singleflight, since this backend avoids extra dependencies). Errors are
// never cached.
type productCatalogueCache struct {
	now      func() time.Time
	mu       sync.Mutex
	entries  map[string]productCatalogueEntry
	inflight map[string]*productCatalogueCall
}

type productCatalogueEntry struct {
	items   []dto.ProductSummary
	expires time.Time
}

type productCatalogueCall struct {
	done  chan struct{}
	items []dto.ProductSummary
	err   error
}

func newProductCatalogueCache(now func() time.Time) *productCatalogueCache {
	return &productCatalogueCache{
		now:      now,
		entries:  map[string]productCatalogueEntry{},
		inflight: map[string]*productCatalogueCall{},
	}
}

// get returns a cached catalogue for key or loads it. The returned slice is
// shared and must be treated as read-only.
func (c *productCatalogueCache) get(ctx context.Context, key string, load func(context.Context, string) ([]dto.ProductSummary, error)) ([]dto.ProductSummary, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && c.now().Before(e.expires) {
		c.mu.Unlock()
		return e.items, nil
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.items, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &productCatalogueCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	// The load is shared, so it must not die with the first caller's request.
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productCatalogueFetchTimeout)
	defer cancel()
	items, err := load(loadCtx, key)

	c.mu.Lock()
	delete(c.inflight, key)
	if err == nil {
		c.store(key, items)
	}
	call.items, call.err = items, err
	c.mu.Unlock()
	close(call.done)
	return items, err
}

// store records items, evicting expired entries first; when the cache is still
// full the new entry is simply not cached. Caller holds c.mu.
func (c *productCatalogueCache) store(key string, items []dto.ProductSummary) {
	now := c.now()
	if _, exists := c.entries[key]; !exists && len(c.entries) >= productCatalogueCacheMaxKeys {
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= productCatalogueCacheMaxKeys {
			return
		}
	}
	c.entries[key] = productCatalogueEntry{items: items, expires: now.Add(productCatalogueCacheTTL)}
}

// SearchProductVersions handles POST /products/{id}/versions/search.
func (h *ProductHandler) SearchProductVersions(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req entity.SearchProductVersionsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchProductVersions(r.Context(), id, req)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchProductVersions failed", "userID", user.UserID, "productID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search product versions.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapSearchProductVersions(result))
}
