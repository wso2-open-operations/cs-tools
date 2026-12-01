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
	"net/http"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// ProductLeadDashboardHandler serves the product-lead dashboard's three reads (internal
// callers) and the daily snapshot write (the scheduler).
type ProductLeadDashboardHandler struct {
	svc service.ProductLeadDashboardService
}

// NewProductLeadDashboardHandler returns the handler.
func NewProductLeadDashboardHandler(svc service.ProductLeadDashboardService) *ProductLeadDashboardHandler {
	return &ProductLeadDashboardHandler{svc: svc}
}

// repeatedParam reads a repeatable query parameter as repeated keys (?products=a&products=b).
// A value is never split on commas: a product name may contain one.
func repeatedParam(raw []string) []string {
	var out []string
	for _, v := range raw {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// GetOverview handles GET /product-work-items/lead-dashboard.
func (h *ProductLeadDashboardHandler) GetOverview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := h.svc.Overview(r.Context(), service.ProductLeadDashboardRequest{
		Products: repeatedParam(q["products"]), Priorities: repeatedParam(q["priorities"]),
	})
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeProductDiscussionJSON(w, http.StatusOK, resp)
}

// GetTimeseries handles GET /product-work-items/lead-dashboard/timeseries.
func (h *ProductLeadDashboardHandler) GetTimeseries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := h.svc.Timeseries(r.Context(), service.ProductLeadTimeseriesRequest{
		Clock: q.Get("clock"), Metric: q.Get("metric"), GroupBy: q.Get("groupBy"), Days: q.Get("days"),
		Products: repeatedParam(q["products"]),
	})
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeProductDiscussionJSON(w, http.StatusOK, resp)
}

// GetItems handles GET /product-work-items/lead-dashboard/items.
func (h *ProductLeadDashboardHandler) GetItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := h.svc.Items(r.Context(), service.ProductLeadItemsRequest{
		Bucket: q.Get("bucket"), Clock: q.Get("clock"),
		Products: repeatedParam(q["products"]), Priorities: repeatedParam(q["priorities"]), Statuses: repeatedParam(q["statuses"]),
		AcknowledgementBuckets: repeatedParam(q["acknowledgementBuckets"]), ResolutionBuckets: repeatedParam(q["resolutionBuckets"]),
		Q: q.Get("q"), Sort: q.Get("sort"), Order: q.Get("order"), Limit: q.Get("limit"), Offset: q.Get("offset"),
	})
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeProductDiscussionJSON(w, http.StatusOK, resp)
}

// WriteSnapshot handles POST /product-work-items/sla-snapshots.
func (h *ProductLeadDashboardHandler) WriteSnapshot(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.WriteSnapshot(r.Context(), r.URL.Query().Get("date"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeProductDiscussionJSON(w, http.StatusOK, resp)
}
