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
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// rotaMonthRe is a month as the night crew read takes it: YYYY-MM.
var rotaMonthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// entityRotaGenerateClient is the one entity-service call the "Generate
// month" action needs. Its own interface rather than a method on
// entityScheduleClient, so nothing that fakes the schedule client changes.
type entityRotaGenerateClient interface {
	GenerateRotaMonth(ctx context.Context, code string, body []byte) ([]byte, error)
	GetRotaNightCrew(ctx context.Context, code, from, to string) ([]byte, error)
	ImportRota(ctx context.Context, code string, dryRun bool, body []byte) ([]byte, error)
	SetRotaSpecialRotation(ctx context.Context, code string, body []byte) ([]byte, error)
}

// RotaGenerateHandler proxies the Team Schedule's "Generate month" action.
// Who may generate is decided by entity-service (a lead of the rota's teams,
// or its admin), as it is for every rota edit; this only forwards the
// caller's request and their identity.
type RotaGenerateHandler struct {
	entity entityRotaGenerateClient
}

// NewRotaGenerateHandler creates a RotaGenerateHandler.
func NewRotaGenerateHandler(entity entityRotaGenerateClient) *RotaGenerateHandler {
	return &RotaGenerateHandler{entity: entity}
}

// GenerateRotaMonth handles POST /team-schedule/rotas/{code}/generate.
func (h *RotaGenerateHandler) GenerateRotaMonth(w http.ResponseWriter, r *http.Request) {
	body, userID, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	var req struct {
		DryRun bool `json:"dryRun"`
	}
	_ = json.Unmarshal(body, &req)

	result, err := h.entity.GenerateRotaMonth(r.Context(), r.PathValue("code"), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GenerateRotaMonth failed", "userID", userID, "err", err)
		// The refusals say what to do next ("regenerate", "that month is
		// over", "needs a lead of one of its teams"), so they reach the lead
		// in entity-service's words; anything else is the generic message.
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict:
				writeError(w, apiErr.StatusCode, upstreamErrorMessageStrict(apiErr.Body, "Failed to generate the rota."))
				return
			}
		}
		mapUpstreamErrorGeneric(w, err, "Failed to generate the rota.")
		return
	}

	status := http.StatusCreated
	if req.DryRun {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
}

// SetRotaSpecialRotation handles PUT /team-schedule/rotas/{code}/special-rotation;
// entity-service decides who may.
func (h *RotaGenerateHandler) SetRotaSpecialRotation(w http.ResponseWriter, r *http.Request) {
	body, userID, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	// A literal null would reach entity-service as "no dates" and switch the
	// span off; only an object ({} or {"startsOn": null} included) may.
	if b := bytes.TrimSpace(body); len(b) == 0 || b[0] != '{' {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.SetRotaSpecialRotation(r.Context(), r.PathValue("code"), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SetRotaSpecialRotation failed", "userID", userID, "err", err)
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict:
				writeError(w, apiErr.StatusCode, upstreamErrorMessageStrict(apiErr.Body, "Failed to switch the special rotation."))
				return
			}
		}
		mapUpstreamErrorGeneric(w, err, "Failed to switch the special rotation.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// ImportRota handles POST /team-schedule/rotas/{code}/import; entity-service decides who may, and its refusals name the entry at fault.
func (h *RotaGenerateHandler) ImportRota(w http.ResponseWriter, r *http.Request) {
	dryRun := false
	if raw := r.URL.Query().Get("dryRun"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "dryRun must be true or false.")
			return
		}
		dryRun = v
	}
	body, userID, ok := readScheduleBody(w, r)
	if !ok {
		return
	}

	result, err := h.entity.ImportRota(r.Context(), r.PathValue("code"), dryRun, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity ImportRota failed", "userID", userID, "err", err)
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict:
				writeError(w, apiErr.StatusCode, upstreamErrorMessageStrict(apiErr.Body, "Failed to import the rota."))
				return
			}
		}
		mapUpstreamErrorGeneric(w, err, "Failed to import the rota.")
		return
	}

	status := http.StatusCreated
	if dryRun {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
}

// GetRotaNightCrew handles GET /team-schedule/rotas/{code}/night-crew: the TZ3
// people each month from..to was generated with. Anyone who can read the
// schedule may read it.
func (h *RotaGenerateHandler) GetRotaNightCrew(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if !rotaMonthRe.MatchString(from) || !rotaMonthRe.MatchString(to) {
		writeError(w, http.StatusBadRequest, "from and to must be months, YYYY-MM.")
		return
	}
	result, err := h.entity.GetRotaNightCrew(r.Context(), r.PathValue("code"), from, to)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetRotaNightCrew failed", "userID", user.UserID, "err", err)
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case http.StatusBadRequest, http.StatusNotFound:
				writeError(w, apiErr.StatusCode, upstreamErrorMessageStrict(apiErr.Body, "Failed to load the night crew."))
				return
			}
		}
		mapUpstreamErrorGeneric(w, err, "Failed to load the night crew.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}
