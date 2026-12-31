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

// Package handler is declared in user_handler.go.
package handler

import (
	"encoding/json"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// ACPProjectHandler handles the account closure process's bulk read.
type ACPProjectHandler struct {
	svc service.ACPProjectService
}

// NewACPProjectHandler constructs an ACPProjectHandler with the given service.
func NewACPProjectHandler(svc service.ACPProjectService) *ACPProjectHandler {
	return &ACPProjectHandler{svc: svc}
}

// SearchACPProjects handles POST /acp/projects/search. The body may be left out.
func (h *ACPProjectHandler) SearchACPProjects(w http.ResponseWriter, r *http.Request) {
	var req domain.SearchACPProjectsRequest
	if !decodeOptionalRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.SearchACPProjects(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
