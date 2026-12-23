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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/registry"
	"golang.org/x/oauth2"
)

// ErrMsgRegistryNotConfigured is the 503 body when REGISTRY_BASE_URL is unset.
const ErrMsgRegistryNotConfigured = "Registry token listing is not configured."

// registryProjectClient is the slice of the entity client this handler needs:
// the project, for the id of the account it belongs to.
type registryProjectClient interface {
	GetProject(ctx context.Context, id string) ([]byte, error)
}

// registryTokenSearcher abstracts the registry service call.
type registryTokenSearcher interface {
	SearchTokens(ctx context.Context, req registry.SearchPayload) ([]registry.Token, error)
}

// RegistryTokenHandler serves the read-only list of a project's registry
// tokens for internal staff. It never creates, changes or revokes a token and
// never returns a secret.
type RegistryTokenHandler struct {
	entity   registryProjectClient
	registry registryTokenSearcher
}

// NewRegistryTokenHandler builds the handler. reg may be nil (REGISTRY_BASE_URL
// unset); the route then answers 503.
func NewRegistryTokenHandler(entity registryProjectClient, reg registryTokenSearcher) *RegistryTokenHandler {
	return &RegistryTokenHandler{entity: entity, registry: reg}
}

// RegistryTokenListResponse is the body of GET /projects/{id}/registry-tokens.
type RegistryTokenListResponse struct {
	Tokens []registry.Token `json:"tokens"`
	Total  int              `json:"total"`
}

// GetProjectRegistryTokens handles GET /projects/{id}/registry-tokens. It
// reads the project from the entity service (so an unknown project is a 404
// and the account id comes from platform data), then lists every token the
// registry service holds for that account and project, unfiltered: disabled
// and expired tokens included, and any token type as sent. A token revoked
// through the customer portal is deleted upstream, so it is not listed.
func (h *RegistryTokenHandler) GetProjectRegistryTokens(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if h.registry == nil {
		writeError(w, http.StatusServiceUnavailable, ErrMsgRegistryNotConfigured)
		return
	}

	raw, err := h.entity.GetProject(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", id, "err", upstreamLogError(err))
		mapUpstreamErrorGeneric(w, err, "Failed to retrieve project.")
		return
	}
	var project struct {
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	if err := json.Unmarshal(raw, &project); err != nil || project.Account.ID == "" {
		slog.ErrorContext(r.Context(), "project response carries no account id", "userID", user.UserID, "projectID", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Failed to retrieve project.")
		return
	}

	tokens, err := h.registry.SearchTokens(r.Context(), registry.SearchPayload{
		AccountID: project.Account.ID, ProjectID: id, IsAdmin: true,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "registry SearchTokens failed", "userID", user.UserID, "projectID", id, "err", upstreamLogError(err))
		mapRegistryError(w, err, "Failed to retrieve registry tokens.")
		return
	}
	if tokens == nil {
		tokens = []registry.Token{}
	}
	for i := range tokens {
		if tokens[i].Permissions == nil {
			tokens[i].Permissions = []registry.Permission{}
		}
	}
	writeJSONValue(w, http.StatusOK, RegistryTokenListResponse{Tokens: tokens, Total: len(tokens)})
}

// upstreamLogError is an upstream error reduced to what is safe to log. An
// *apierror.Error carries the upstream's whole response body, which can hold
// user metadata, so only its status is kept. The same goes for a token
// endpoint failure (*oauth2.RetrieveError). Any other failure (transport,
// timeout) has no upstream body and is logged as is.
func upstreamLogError(err error) any {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) {
		return fmt.Sprintf("registry returned %d", apiErr.StatusCode)
	}
	var tokenErr *oauth2.RetrieveError
	if errors.As(err, &tokenErr) {
		if tokenErr.Response != nil {
			return fmt.Sprintf("token endpoint returned %d", tokenErr.Response.StatusCode)
		}
		return "token request failed"
	}
	return err
}

// mapRegistryError is mapUpstreamErrorGeneric for the registry service, with
// one difference: the registry's own 401/403/404 are about this backend's
// credentials or the registry's routing, not about the caller or the project,
// so they must not surface as the caller's 401/403/404. They become a 502.
func mapRegistryError(w http.ResponseWriter, err error, fallbackMsg string) {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			writeError(w, http.StatusBadGateway, fallbackMsg)
			return
		}
	}
	mapUpstreamErrorGeneric(w, err, fallbackMsg)
}
