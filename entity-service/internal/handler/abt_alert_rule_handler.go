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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// ABTAlertRuleHandler serves the ABT case alert spaces. The service checks the
// caller on every route.
type ABTAlertRuleHandler struct {
	svc service.ABTAlertRuleService
}

// NewABTAlertRuleHandler constructs an ABTAlertRuleHandler.
func NewABTAlertRuleHandler(svc service.ABTAlertRuleService) *ABTAlertRuleHandler {
	return &ABTAlertRuleHandler{svc: svc}
}

// ListRules handles GET /team-schedule/abt-alerts/rules.
func (h *ABTAlertRuleHandler) ListRules(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.List(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeCaseAlertJSON(w, http.StatusOK, resp)
}

// CreateRule handles POST /team-schedule/abt-alerts/rules.
func (h *ABTAlertRuleHandler) CreateRule(w http.ResponseWriter, r *http.Request) {
	var req domain.SaveABTAlertRuleRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	rule, err := h.svc.Create(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeCaseAlertJSON(w, http.StatusCreated, rule)
}

// UpdateRule handles PATCH /team-schedule/abt-alerts/rules/{ruleId}.
func (h *ABTAlertRuleHandler) UpdateRule(w http.ResponseWriter, r *http.Request) {
	var req domain.SaveABTAlertRuleRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	rule, err := h.svc.Update(r.Context(), r.PathValue("ruleId"), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeCaseAlertJSON(w, http.StatusOK, rule)
}

// DeleteRule handles DELETE /team-schedule/abt-alerts/rules/{ruleId}.
func (h *ABTAlertRuleHandler) DeleteRule(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), r.PathValue("ruleId")); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SendTestCard handles POST /team-schedule/abt-alerts/rules/{ruleId}/test.
func (h *ABTAlertRuleHandler) SendTestCard(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.SendTestCard(r.Context(), r.PathValue("ruleId"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeCaseAlertJSON(w, http.StatusOK, resp)
}

// GetRuntime handles GET /team-schedule/abt-alerts/runtime.
func (h *ABTAlertRuleHandler) GetRuntime(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.Runtime(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeCaseAlertJSON(w, http.StatusOK, resp)
}
