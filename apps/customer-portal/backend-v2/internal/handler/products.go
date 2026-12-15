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
	"log/slog"
	"net/http"
	"strconv"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/middleware"
)

const (
	defaultProductsOffset = 0
	defaultProductsLimit  = 10

	// maxProductsLimit caps a caller's page size; maxProductsSearchQueryLen
	// caps the free-text query forwarded upstream.
	maxProductsLimit          = 100
	maxProductsSearchQueryLen = 200

	// upstreamProductsPageSize is entity-service's maximum page size, and
	// maxUpstreamProductPages bounds the fetch loop (500 x 40 products).
	upstreamProductsPageSize = 500
	maxUpstreamProductPages  = 40
)

// entityProductClient abstracts the entity-service product operations used by ProductHandler.
type entityProductClient interface {
	SearchProducts(ctx context.Context, req entity.SearchProductsRequest) (entity.SearchProductsResponse, error)
	SearchProductVersions(ctx context.Context, productID string, req entity.SearchProductVersionsRequest) (entity.SearchProductVersionsResponse, error)
}

// ProductHandler handles HTTP requests for product operations.
type ProductHandler struct {
	entity entityProductClient
}

// NewProductHandler creates a ProductHandler backed by the given entity client.
func NewProductHandler(entity entityProductClient) *ProductHandler {
	return &ProductHandler{entity: entity}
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
		mapUpstreamError(w, err, "Failed to retrieve products.")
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
	if len(req.SearchQuery) > maxProductsSearchQueryLen {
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
		mapUpstreamError(w, err, "Failed to search products.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.PageProducts(items, offset, limit))
}

// listCustomerProducts is the shared helper behind both routes. It reads the
// whole catalogue from entity-service (pages of upstreamProductsPageSize,
// looping until the reported total is reached), then keeps only
// customer-visible products matching class. Filtering must happen on the
// complete list, before the caller paginates.
func (h *ProductHandler) listCustomerProducts(ctx context.Context, class, searchQuery string) ([]dto.ProductSummary, error) {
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
			break
		}
	}
	return dto.FilterCustomerVisibleProducts(all, class), nil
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
