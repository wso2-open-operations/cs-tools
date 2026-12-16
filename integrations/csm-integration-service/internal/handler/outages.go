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
	"io"
	"log/slog"
	"net/http"
)

// entityOutageClient abstracts the entity service outage operations used by
// OutageHandler. Read-only and M2M-safe: entity-service serves outages from
// Postgres and needs no forwarded end-user identity for them.
type entityOutageClient interface {
	SearchOutages(ctx context.Context, body []byte) ([]byte, error)
	GetOutage(ctx context.Context, id string) ([]byte, error)
}

// OutageHandler handles HTTP requests for outage reads, delegating to the entity
// service for data access. See AccountHandler's doc comment: there is no end-user
// identity checked here — Choreo's API Manager gateway is the trust boundary for
// this service's M2M/third-party consumers.
type OutageHandler struct {
	entity entityOutageClient
}

// NewOutageHandler creates an OutageHandler backed by the given entity client.
func NewOutageHandler(entity entityOutageClient) *OutageHandler {
	return &OutageHandler{entity: entity}
}

// SearchOutages handles POST /outages/search. The body is optional and is
// forwarded as-is (`{}` when empty); entity-service applies its own defaults (a six-month
// begin lookback when no beginFrom is given) and field validation.
func (h *OutageHandler) SearchOutages(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	// Entity-service's outage search decodes its body strictly, so an empty one
	// is a 400 there even though its spec calls the body optional. Send `{}`.
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	} else if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchOutages(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchOutages failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search outages.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// GetOutage handles GET /outages/{id}.
func (h *OutageHandler) GetOutage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	result, err := h.entity.GetOutage(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetOutage failed", "outageID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve outage.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}
