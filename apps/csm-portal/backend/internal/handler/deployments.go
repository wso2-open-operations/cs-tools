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
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// duplicateInternalAppUpstreamMsg is the entity service's refusal for an internal app
// the deployment already holds; the portal answers it with its own fixed text.
const (
	duplicateInternalAppUpstreamMsg  = "already deployed in this deployment"
	ErrMsgInternalAppAlreadyDeployed = "This internal app is already deployed in this deployment."
)

// injectDeploymentID merges a deployment ID into a JSON request body as deploymentIds: [id].
func injectDeploymentID(body []byte, deploymentID string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = make(map[string]json.RawMessage)
	}
	ids, err := json.Marshal([]string{deploymentID})
	if err != nil {
		return nil, err
	}
	m["deploymentIds"] = ids
	return json.Marshal(m)
}

// injectDeploymentIDField merges a deployment ID into a JSON request body as deploymentId: id.
func injectDeploymentIDField(body []byte, deploymentID string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("request body must be a JSON object")
	}
	id, err := json.Marshal(deploymentID)
	if err != nil {
		return nil, err
	}
	m["deploymentId"] = id
	return json.Marshal(m)
}

// entityDeploymentClient abstracts the entity service deployment operations used by DeploymentHandler.
type entityDeploymentClient interface {
	PostDeployment(ctx context.Context, body []byte) ([]byte, error)
	SearchDeployments(ctx context.Context, body []byte) ([]byte, error)
	SearchDeployedProducts(ctx context.Context, body []byte) ([]byte, error)
	SearchProjectsByProductVersion(ctx context.Context, body []byte) ([]byte, error)
	PatchDeployment(ctx context.Context, deploymentID string, body []byte) ([]byte, error)
	SetDeploymentAirGapped(ctx context.Context, deploymentID string, body []byte) ([]byte, error)
	PostDeployedProduct(ctx context.Context, body []byte) ([]byte, error)
	PatchDeployedProduct(ctx context.Context, deployedProductID string, body []byte) ([]byte, error)
}

// DeploymentHandler handles HTTP requests for deployment operations, delegating to the
// entity service for data access.
type DeploymentHandler struct {
	entity entityDeploymentClient
}

// NewDeploymentHandler creates a DeploymentHandler backed by the given entity client.
func NewDeploymentHandler(entity entityDeploymentClient) *DeploymentHandler {
	return &DeploymentHandler{entity: entity}
}

// PostDeployment handles POST /deployments.
// Forwards the request body directly to the entity service and returns 201 on success.
func (h *DeploymentHandler) PostDeployment(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.PostDeployment(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PostDeployment failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to create deployment.")
		return
	}

	writeJSON(w, http.StatusCreated, result)
}

// PatchDeployment handles PATCH /deployments/{id}.
// Accepts name, type, description (detail fields) or active=false (deactivation) and forwards to the entity service.
func (h *DeploymentHandler) PatchDeployment(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	deploymentID := r.PathValue("id")
	if deploymentID == "" || !uuidRe.MatchString(deploymentID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.PatchDeployment(r.Context(), deploymentID, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PatchDeployment failed", "userID", user.UserID, "deploymentID", deploymentID, "err", err)
		mapUpstreamError(w, err, "Failed to update deployment.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// setDeploymentAirGappedRequest is the only body PUT /deployments/{id}/air-gapped accepts.
type setDeploymentAirGappedRequest struct {
	AirGapped *bool `json:"airGapped"`
}

// SetDeploymentAirGapped handles PUT /deployments/{id}/air-gapped.
// Marks a deployment air-gapped (its products cannot reach WSO2, so the licences
// PCS issues for it tell them not to publish usage online) or clears the mark.
// Entity-service only lets internal callers set it and leaves restricting it to
// staff to the portal backend, which the route's PermWrite does. The body must be
// {"airGapped": true|false}; only that field is forwarded.
func (h *DeploymentHandler) SetDeploymentAirGapped(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	deploymentID := r.PathValue("id")
	if deploymentID == "" || !uuidRe.MatchString(deploymentID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	var req setDeploymentAirGappedRequest
	if err := json.Unmarshal(body, &req); err != nil || req.AirGapped == nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	forward, err := json.Marshal(req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, ErrMsgInternal)
		return
	}

	result, err := h.entity.SetDeploymentAirGapped(r.Context(), deploymentID, forward)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SetDeploymentAirGapped failed", "userID", user.UserID, "deploymentID", deploymentID, "err", err)
		mapUpstreamError(w, err, "Failed to update the deployment's air-gapped setting.")
		return
	}

	slog.InfoContext(r.Context(), "deployment air-gapped setting changed", "userID", user.UserID, "deploymentID", deploymentID, "airGapped", *req.AirGapped)
	writeJSON(w, http.StatusOK, result)
}

// SearchDeployments handles POST /deployments/search.
// Project IDs and other filters are accepted directly in the request body.
func (h *DeploymentHandler) SearchDeployments(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchDeployments(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchDeployments failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to search deployments.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// SearchDeployedProducts handles POST /deployments/{id}/products/search.
func (h *DeploymentHandler) SearchDeployedProducts(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	deploymentID := r.PathValue("id")
	if deploymentID == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityBody, err := injectDeploymentID(body, deploymentID)
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchDeployedProducts(r.Context(), entityBody)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchDeployedProducts failed", "userID", user.UserID, "deploymentID", deploymentID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to search deployed products.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// SearchProjectsByProductVersion handles POST /deployed-products/projects/search.
func (h *DeploymentHandler) SearchProjectsByProductVersion(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchProjectsByProductVersion(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchProjectsByProductVersion failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to search projects by product version.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// PostDeployedProduct handles POST /deployments/{id}/products.
// The deployment ID from the path is injected into the body as deploymentId before forwarding.
func (h *DeploymentHandler) PostDeployedProduct(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	deploymentID := r.PathValue("id")
	if deploymentID == "" || !uuidRe.MatchString(deploymentID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityBody, err := injectDeploymentIDField(body, deploymentID)
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.PostDeployedProduct(r.Context(), entityBody)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PostDeployedProduct failed", "userID", user.UserID, "deploymentID", deploymentID, "err", err)
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict &&
			strings.Contains(upstreamErrorMessage(apiErr.Body, ""), duplicateInternalAppUpstreamMsg) {
			writeError(w, http.StatusConflict, ErrMsgInternalAppAlreadyDeployed)
			return
		}
		mapUpstreamErrorGeneric(w, err, "Failed to create deployed product.")
		return
	}

	writeJSON(w, http.StatusCreated, result)
}

// PatchDeployedProduct handles PATCH /deployments/{id}/products/{productId}.
// The {productId} is the deployed product ID forwarded to the entity service.
func (h *DeploymentHandler) PatchDeployedProduct(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	deploymentID := r.PathValue("deploymentId")
	if deploymentID == "" || !uuidRe.MatchString(deploymentID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	productID := r.PathValue("productId")
	if productID == "" || !uuidRe.MatchString(productID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityBody, err := injectDeploymentIDField(body, deploymentID)
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.PatchDeployedProduct(r.Context(), productID, entityBody)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PatchDeployedProduct failed", "userID", user.UserID, "deploymentID", deploymentID, "productID", productID, "err", err)
		mapUpstreamError(w, err, "Failed to update deployed product.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}
