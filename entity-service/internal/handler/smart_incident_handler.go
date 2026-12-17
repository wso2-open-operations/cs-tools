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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// SmartIncidentHandler serves an incident's smart incident.
type SmartIncidentHandler struct {
	svc service.SmartIncidentReadService
}

// NewSmartIncidentHandler returns a SmartIncidentHandler.
func NewSmartIncidentHandler(svc service.SmartIncidentReadService) *SmartIncidentHandler {
	return &SmartIncidentHandler{svc: svc}
}

// GetIncidentSmartIncident handles GET /incidents/{id}/smart-incident: the analysis when the incident is a smart
// incident, and the smart incidents that grouped its alerts.
func (h *SmartIncidentHandler) GetIncidentSmartIncident(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.IncidentSmartIncident(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeSreAlertJSON(w, resp)
}
