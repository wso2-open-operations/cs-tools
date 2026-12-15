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
	"strings"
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
// /products route, so the handler calls POST /products/search with the
// customer-visible class set; entity-service filters before paginating, so
// totalRecords/hasMore describe the filtered set. internal_app and anything
// outside software/service/product_model is never requested, with or without
// class.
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
	h.writeCustomerProducts(w, r, user.UserID, r.URL.Query().Get("class"), "", offset, limit, "Failed to retrieve products.")
}

// SearchProducts handles POST /products/search. The body's class is only a
// hint that narrows the customer-visible set (software, service,
// product_model); an unrecognized value, internal_app included, is a 400.
// Only customer-visible classes are ever requested from entity-service, so no
// body content can surface a customer-invisible product.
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
	// Surrounding whitespace is never part of a name match, so it is dropped
	// before the length cap.
	req.SearchQuery = strings.TrimSpace(req.SearchQuery)
	if utf8.RuneCountInString(req.SearchQuery) > maxProductsSearchQueryLen {
		writeError(w, http.StatusBadRequest, "searchQuery is too long.")
		return
	}
	if !dto.ValidateRequestedProductClass(req.Class) {
		writeError(w, http.StatusBadRequest, "class must be one of product_model, software or service.")
		return
	}

	h.writeCustomerProducts(w, r, user.UserID, req.Class, req.SearchQuery, offset, limit, "Failed to search products.")
}

// writeCustomerProducts is the shared tail of both routes: one page from
// entity-service, filtered to the customer-visible classes there. A class
// that maps to no visible class (GET only; POST rejects it earlier) is an
// empty page without an upstream call.
func (h *ProductHandler) writeCustomerProducts(w http.ResponseWriter, r *http.Request, userID, class, searchQuery string, offset, limit int, errMsg string) {
	classes := dto.CustomerProductClasses(class)
	if len(classes) == 0 {
		writeJSONValue(w, http.StatusOK, dto.SearchProductsResponse{Products: []dto.ProductSummary{}, Limit: limit, Offset: offset})
		return
	}
	res, err := h.entity.SearchProducts(r.Context(), entity.SearchProductsRequest{
		Pagination:  entity.Pagination{Offset: offset, Limit: limit},
		SearchQuery: searchQuery,
		Classes:     classes,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchProducts failed", "userID", userID, "err", summarizeErr(err))
		mapUpstreamError(w, err, errMsg)
		return
	}
	// Deploy-order safety net, not a filter: an entity-service that predates
	// the classes field ignores it, so refuse the whole page rather than
	// serve a customer-invisible product.
	bad := 0
	for _, p := range res.Products {
		if !dto.IsCustomerVisibleProductClass(p.Class) {
			bad++
		}
	}
	if bad > 0 {
		slog.ErrorContext(r.Context(), "entity SearchProducts returned customer-invisible products; is entity-service older than the classes field?", "count", bad)
		writeError(w, http.StatusInternalServerError, errMsg)
		return
	}
	writeJSONValue(w, http.StatusOK, dto.MapSearchProducts(res))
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
