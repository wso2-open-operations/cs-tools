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
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/productconsumption"
)

// licenseProvisioningWriteDeadline extends the response write deadline for
// GetDeploymentLicense beyond the server's global WriteTimeout (see
// cmd/server/main.go) — in legacy license mode ProcessLicenseDownload can
// make up to 5 sequential upstream requests, and in service mode the upstream
// service performs provisioning itself; either can plausibly exceed the
// global timeout under normal network latency.
const licenseProvisioningWriteDeadline = 2 * time.Minute

// productConsumptionClient abstracts the upstream product-consumption
// service operations used by ProductConsumptionHandler.
type productConsumptionClient interface {
	ProcessLicenseDownload(ctx context.Context, req productconsumption.LicenseDownloadRequest) (productconsumption.License, error)
	ImportDeploymentUsage(ctx context.Context, email string, zipFile []byte) (productconsumption.ImportUsageResponse, error)
}

// entityProjectAccessChecker is the subset of entityProjectClient needed to
// verify the caller has access to a project before provisioning a license.
type entityProjectAccessChecker interface {
	GetProject(ctx context.Context, id string) (entity.ProjectDetailsView, error)
	SearchDeployments(ctx context.Context, req entity.SearchDeploymentsRequest) (entity.SearchDeploymentsResponse, error)
}

// ProductConsumptionHandler handles HTTP requests for the product-consumption
// feature: deployment license provisioning/download and deployment usage
// import. Calls a separate upstream service (not entity-service) — see
// internal/productconsumption's package doc comment.
type ProductConsumptionHandler struct {
	productConsumption productConsumptionClient
	entity             entityProjectAccessChecker
	usageImportMode    productconsumption.UsageImportMode
}

// NewProductConsumptionHandler creates a ProductConsumptionHandler backed by
// the given product-consumption and entity clients.
func NewProductConsumptionHandler(productConsumption productConsumptionClient, entityClient entityProjectAccessChecker) *ProductConsumptionHandler {
	return &ProductConsumptionHandler{productConsumption: productConsumption, entity: entityClient}
}

// WithUsageImportMode selects how ImportDeploymentUsage treats an uploaded
// report. The zero value (and UsageImportModeService) is the default: the
// report's deployment must be visible to the caller. UsageImportModeLegacy
// forwards the upload without that check.
func (h *ProductConsumptionHandler) WithUsageImportMode(mode productconsumption.UsageImportMode) *ProductConsumptionHandler {
	h.usageImportMode = mode
	return h
}

// GetDeploymentLicense handles POST /projects/{projectId}/deployments/{deploymentId}/license.
func (h *ProductConsumptionHandler) GetDeploymentLicense(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	// The owned view is read only. Provisioning a license writes to another
	// service, which entity-service's own read-only refusal never sees.
	if entity.PortalViewFromContext(r.Context()) == entity.PortalViewOwned {
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return
	}

	// See licenseProvisioningWriteDeadline's doc comment. Best-effort: an
	// unrecognized ResponseWriter simply keeps the server's default timeout.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(licenseProvisioningWriteDeadline))

	projectID := r.PathValue("projectId")
	deploymentID := r.PathValue("deploymentId")
	if !uuidRe.MatchString(projectID) || !uuidRe.MatchString(deploymentID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	// Verify the caller can access this project before provisioning
	// anything — entity-service's own project-access check is the
	// authorization gate here.
	if _, err := h.entity.GetProject(r.Context(), projectID); err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project details.")
		return
	}

	license, err := h.productConsumption.ProcessLicenseDownload(r.Context(), productconsumption.LicenseDownloadRequest{
		Email:        user.Email,
		DeploymentID: deploymentID,
		ProjectID:    projectID,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "productconsumption ProcessLicenseDownload failed", "userID", user.UserID, "projectID", projectID, "deploymentID", deploymentID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve license.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapLicense(license))
}

// ImportDeploymentUsage handles POST /deployment-usages. The request body is
// a raw zip file, not JSON.
func (h *ProductConsumptionHandler) ImportDeploymentUsage(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	// The owned view is read only. Importing usage writes to another service,
	// which entity-service's own read-only refusal never sees.
	if entity.PortalViewFromContext(r.Context()) == entity.PortalViewOwned {
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return
	}

	contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
	if contentType != "application/zip" && contentType != "application/x-zip-compressed" {
		writeError(w, http.StatusBadRequest, "Request body must be a zip file.")
		return
	}

	zipFile, ok := readBinaryBody(w, r, maxZipUploadBytes)
	if !ok {
		return
	}

	// The one dispatch point for PRODUCT_CONSUMPTION_USAGE_IMPORT_MODE. In
	// legacy mode the upload is forwarded as is, with no report inspection and no
	// visibility check.
	if h.usageImportMode != productconsumption.UsageImportModeLegacy {
		if !h.checkUsageReportVisible(w, r, user.UserID, zipFile) {
			return
		}
	}

	result, err := h.productConsumption.ImportDeploymentUsage(r.Context(), user.Email, zipFile)
	if err != nil {
		slog.ErrorContext(r.Context(), "productconsumption ImportDeploymentUsage failed", "userID", user.UserID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to import deployment usage data.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapImportDeploymentUsage(result))
}

// checkUsageReportVisible is the service-mode pre-check of ImportDeploymentUsage.
// The upload names no project, so the report's own deployment number decides
// whose usage it is, and the caller must be able to see that deployment: the
// search runs as the caller, so entity-service returns it only to an internal
// user or a registered contact of its project. The product-consumption service
// then verifies the report's signature against that deployment's key. It writes
// the error response and returns false when the import must not proceed.
func (h *ProductConsumptionHandler) checkUsageReportVisible(w http.ResponseWriter, r *http.Request, userID string, zipFile []byte) bool {
	deploymentNumber, err := usageReportDeploymentNumber(zipFile)
	if err != nil {
		writeError(w, http.StatusBadRequest, "The uploaded file is not a usage report exported by a WSO2 product.")
		return false
	}
	deployments, err := h.entity.SearchDeployments(r.Context(), entity.SearchDeploymentsRequest{
		Pagination:      entity.Pagination{Limit: 1},
		Numbers:         []string{deploymentNumber},
		IncludeInactive: true,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchDeployments failed", "userID", userID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to import deployment usage data.")
		return false
	}
	if len(deployments.Deployments) == 0 {
		writeError(w, http.StatusNotFound, "The report's deployment was not found.")
		return false
	}
	return true
}
