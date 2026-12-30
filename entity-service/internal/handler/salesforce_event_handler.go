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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package handler

import (
	"log/slog"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// SalesforceEventHandler handles POST /salesforce/events.
type SalesforceEventHandler struct {
	svc service.SalesforceEventService
}

// NewSalesforceEventHandler constructs a SalesforceEventHandler.
func NewSalesforceEventHandler(svc service.SalesforceEventService) *SalesforceEventHandler {
	return &SalesforceEventHandler{svc: svc}
}

// HandleEvent handles POST /salesforce/events. Success is 204 so ASB only
// needs a 2xx and the subscriber does not parse a body.
func (h *SalesforceEventHandler) HandleEvent(w http.ResponseWriter, r *http.Request) {
	var req domain.SalesforceEventRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	if err := h.svc.HandleEvent(r.Context(), req); err != nil {
		// writeServiceError does not name the record, and omits the cause for some
		// errors, so both are logged here.
		slog.WarnContext(r.Context(), "salesforce: event failed",
			"eventType", sanitizeLog(req.EventType), "entity", sanitizeLog(req.Entity),
			"referenceId", sanitizeLog(req.ReferenceID),
			"error", sanitizeLog(err.Error()),
			"correlationId", middleware.CorrelationIDFromContext(r.Context()))
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
