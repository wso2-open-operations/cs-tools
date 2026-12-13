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

// LogCollectionHandler serves the routes the CSM portal backend uses to start
// a Component Log Request's log collection and to delete its logs.
type LogCollectionHandler struct {
	svc service.LogCollectionService
}

// NewLogCollectionHandler constructs a LogCollectionHandler.
func NewLogCollectionHandler(svc service.LogCollectionService) *LogCollectionHandler {
	return &LogCollectionHandler{svc: svc}
}

// Start handles POST /cases/{id}/log-collection.
// 202: the pipeline runs after this returns.
func (h *LogCollectionHandler) Start(w http.ResponseWriter, r *http.Request) {
	var req domain.StartLogCollectionRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	if err := h.svc.Start(r.Context(), r.PathValue("id"), req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// Purge handles DELETE /cases/{id}/log-collection.
// 202: the pipeline deletes the logs once its grace period ends.
func (h *LogCollectionHandler) Purge(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Purge(r.Context(), r.PathValue("id")); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
