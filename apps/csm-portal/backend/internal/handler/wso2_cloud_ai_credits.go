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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/wso2cloud"
)

const (
	errMsgWso2CloudAIUsageNotConnected = "WSO2 Cloud is not connected yet, so AI credit usage cannot be loaded."
	errMsgWso2CloudAIUsageFailed       = "Failed to load AI credit usage."
	errMsgWso2CloudAIUsageDown         = "WSO2 Cloud billing could not answer just now. Try again later."
	errMsgWso2CloudAIUsagePeriod       = "period must be current or previous."
	errMsgWso2CloudAIUsagePaging       = "limit must be 1 to 100 and offset 0 or more."
)

// defaultAICreditsPage is how many organizations a page lists when the caller names no limit.
const defaultAICreditsPage = 25

// maxAICreditsOffset bounds paging, so a caller cannot ask billing for an absurd offset.
const maxAICreditsOffset = 100_000

// WithAICredits lets the AI credit routes read usage from WSO2 Cloud's billing,
// in the regions WithSubscriptions set. Without it they answer that WSO2 Cloud
// is not connected.
func (h *Wso2CloudRequestHandler) WithAICredits(r wso2cloud.AICreditsReader) *Wso2CloudRequestHandler {
	h.aiCredits = r
	return h
}

// aiCreditsRegion reads ?region=, which must be one of this deployment's
// regions; it may be left out when there is one. It writes the refusal itself.
func (h *Wso2CloudRequestHandler) aiCreditsRegion(w http.ResponseWriter, r *http.Request) (string, bool) {
	if len(h.regions) == 0 {
		return "", true
	}
	region, err := wso2cloud.PickRegion(r.URL.Query().Get("region"), h.regions)
	if err != nil {
		writeError(w, http.StatusBadRequest, regionMessage(err, h.regions))
		return "", false
	}
	return region, true
}

// aiCreditsPeriod reads ?period=, current (the default) or previous.
func aiCreditsPeriod(w http.ResponseWriter, r *http.Request) (string, bool) {
	switch p := strings.TrimSpace(r.URL.Query().Get("period")); p {
	case "", wso2cloud.PeriodCurrent:
		return wso2cloud.PeriodCurrent, true
	case wso2cloud.PeriodPrevious:
		return p, true
	default:
		writeError(w, http.StatusBadRequest, errMsgWso2CloudAIUsagePeriod)
		return "", false
	}
}

// writeAICreditsError maps a failed billing read. A 404 means billing does not
// have the AI credits metric in that region yet (it is turned on per
// environment); a 503 that billing's metering store is not ready.
func writeAICreditsError(w http.ResponseWriter, err error, region string) {
	var refused *wso2cloud.APIError
	switch {
	case errors.Is(err, wso2cloud.ErrNotConnected):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudAIUsageNotConnected)
	case errors.Is(err, wso2cloud.ErrBillingUnavailable):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudAIUsageDown)
	case errors.As(err, &refused) && refused.Status == http.StatusNotFound:
		where := "this environment"
		if region != "" {
			where = "the " + strings.ToUpper(region) + " region"
		}
		writeError(w, http.StatusNotFound, fmt.Sprintf("AI credit usage is not available in %s yet.", where))
	default:
		writeError(w, http.StatusBadGateway, errMsgWso2CloudAIUsageFailed)
	}
}

// ListAICredits handles GET /wso2-cloud/ai-credits: a page of the
// organizations' console agent AI credit usage in a region and period
// (?region, ?period=current|previous, ?limit (1-100, default 25), ?offset),
// highest percent used first. Every call is written to WSO2 Cloud's audit log
// against the caller.
func (h *Wso2CloudRequestHandler) ListAICredits(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	if h.aiCredits == nil {
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudAIUsageNotConnected)
		return
	}
	region, ok := h.aiCreditsRegion(w, r)
	if !ok {
		return
	}
	period, ok := aiCreditsPeriod(w, r)
	if !ok {
		return
	}
	limit, offset := defaultAICreditsPage, 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > wso2cloud.MaxAICreditsPage {
			writeError(w, http.StatusBadRequest, errMsgWso2CloudAIUsagePaging)
			return
		}
		limit = n
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxAICreditsOffset {
			writeError(w, http.StatusBadRequest, errMsgWso2CloudAIUsagePaging)
			return
		}
		offset = n
	}
	if !h.allowBillingRead(w, r, user) {
		return
	}
	page, err := h.aiCredits.ListAICredits(wso2cloud.WithActingUser(r.Context(), user.UserID), region, period, limit, offset)
	if err != nil {
		slog.ErrorContext(r.Context(), "wso2 cloud: list AI credit usage failed", "userID", user.UserID, "region", region, "err", err)
		writeAICreditsError(w, err, region)
		return
	}
	if page.Organizations == nil {
		page.Organizations = []wso2cloud.AICreditUsage{}
	}
	writeJSONValue(w, http.StatusOK, page)
}

// GetAICreditStats handles GET /wso2-cloud/ai-credits/stats: the period's
// totals in a region (?region, ?period).
func (h *Wso2CloudRequestHandler) GetAICreditStats(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	if h.aiCredits == nil {
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudAIUsageNotConnected)
		return
	}
	region, ok := h.aiCreditsRegion(w, r)
	if !ok {
		return
	}
	period, ok := aiCreditsPeriod(w, r)
	if !ok {
		return
	}
	if !h.allowBillingRead(w, r, user) {
		return
	}
	stats, err := h.aiCredits.AICreditStats(wso2cloud.WithActingUser(r.Context(), user.UserID), region, period)
	if err != nil {
		slog.ErrorContext(r.Context(), "wso2 cloud: AI credit stats failed", "userID", user.UserID, "region", region, "err", err)
		writeAICreditsError(w, err, region)
		return
	}
	writeJSONValue(w, http.StatusOK, stats)
}

// ListAICreditOverrides handles GET /wso2-cloud/organizations/{orgId}/ai-credit-overrides:
// the organization's AI credit overrides in a region, active and ended
// (?region). Read for one organization at a time, when a raise is being
// requested, never per row of the list.
func (h *Wso2CloudRequestHandler) ListAICreditOverrides(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	orgID := r.PathValue("orgId")
	if !uuidRe.MatchString(orgID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if h.aiCredits == nil {
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudAIUsageNotConnected)
		return
	}
	region, ok := h.aiCreditsRegion(w, r)
	if !ok {
		return
	}
	if !h.allowBillingRead(w, r, user) {
		return
	}
	overrides, err := h.aiCredits.ListAICreditOverrides(wso2cloud.WithActingUser(r.Context(), user.UserID), region, strings.ToLower(orgID))
	if err != nil {
		slog.ErrorContext(r.Context(), "wso2 cloud: list AI credit overrides failed", "userID", user.UserID, "orgId", orgID, "region", region, "err", err)
		writeAICreditsError(w, err, region)
		return
	}
	if overrides == nil {
		overrides = []wso2cloud.AICreditOverride{}
	}
	writeJSONValue(w, http.StatusOK, map[string]any{"overrides": overrides})
}
