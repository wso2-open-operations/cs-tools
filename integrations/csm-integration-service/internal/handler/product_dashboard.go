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
	"context"
	"log/slog"
	"net/http"
)

// entityProductDashboardClient abstracts the entity service's product lead
// dashboard reads used by ProductDashboardHandler. Each takes the caller's raw
// query string.
type entityProductDashboardClient interface {
	GetProductDashboardOverview(ctx context.Context, rawQuery string) ([]byte, error)
	GetProductDashboardTimeseries(ctx context.Context, rawQuery string) ([]byte, error)
	GetProductDashboardItems(ctx context.Context, rawQuery string) ([]byte, error)
}

// ProductDashboardHandler serves the product lead dashboard's three reads,
// delegating to the entity service.
//
// Like the cloud status reads, these are published as an API of their own
// (product-dashboard.openapi.yaml) so the dashboard's application subscribes to
// them without access to the rest of this service. They are pure passthroughs:
// the query string (repeatable keys such as products and priorities) is
// forwarded unchanged, validation is entity-service's, and the response body is
// returned as received.
type ProductDashboardHandler struct {
	entity entityProductDashboardClient
}

// NewProductDashboardHandler creates a ProductDashboardHandler backed by the
// given entity client.
func NewProductDashboardHandler(entity entityProductDashboardClient) *ProductDashboardHandler {
	return &ProductDashboardHandler{entity: entity}
}

// GetOverview handles GET /product-dashboard/overview.
func (h *ProductDashboardHandler) GetOverview(w http.ResponseWriter, r *http.Request) {
	result, err := h.entity.GetProductDashboardOverview(r.Context(), r.URL.RawQuery)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProductDashboardOverview failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to fetch product dashboard overview.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// GetTimeseries handles GET /product-dashboard/timeseries.
func (h *ProductDashboardHandler) GetTimeseries(w http.ResponseWriter, r *http.Request) {
	result, err := h.entity.GetProductDashboardTimeseries(r.Context(), r.URL.RawQuery)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProductDashboardTimeseries failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to fetch product dashboard timeseries.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// GetItems handles GET /product-dashboard/items.
func (h *ProductDashboardHandler) GetItems(w http.ResponseWriter, r *http.Request) {
	result, err := h.entity.GetProductDashboardItems(r.Context(), r.URL.RawQuery)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProductDashboardItems failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to fetch product dashboard items.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}
