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
	"encoding/json"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// WSO2CloudRequestHandler serves the requests raised from the CSM portal's WSO2 Cloud tab.
type WSO2CloudRequestHandler struct {
	svc service.WSO2CloudRequestService
}

// NewWSO2CloudRequestHandler constructs a WSO2CloudRequestHandler.
func NewWSO2CloudRequestHandler(svc service.WSO2CloudRequestService) *WSO2CloudRequestHandler {
	return &WSO2CloudRequestHandler{svc: svc}
}

func writeWSO2CloudRequestJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// CreateWSO2CloudRequest handles POST /wso2-cloud-requests.
func (h *WSO2CloudRequestHandler) CreateWSO2CloudRequest(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateWSO2CloudRequestRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	out, err := h.svc.Create(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusCreated, out)
}

// SearchWSO2CloudRequests handles POST /wso2-cloud-requests/search.
func (h *WSO2CloudRequestHandler) SearchWSO2CloudRequests(w http.ResponseWriter, r *http.Request) {
	var req domain.SearchWSO2CloudRequestsRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	out, err := h.svc.Search(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// GetWSO2CloudRequest handles GET /wso2-cloud-requests/{id}.
func (h *WSO2CloudRequestHandler) GetWSO2CloudRequest(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// ResolveWSO2CloudRequest handles POST /wso2-cloud-requests/{id}/resolve.
func (h *WSO2CloudRequestHandler) ResolveWSO2CloudRequest(w http.ResponseWriter, r *http.Request) {
	var req domain.ResolveWSO2CloudRequestRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	out, err := h.svc.Resolve(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// SetWSO2CloudRequestBillingAccount handles POST /wso2-cloud-requests/{id}/billing-account.
func (h *WSO2CloudRequestHandler) SetWSO2CloudRequestBillingAccount(w http.ResponseWriter, r *http.Request) {
	var req domain.SetWSO2CloudBillingAccountRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	out, err := h.svc.SetBillingAccount(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// DeleteWSO2CloudRequest handles DELETE /wso2-cloud-requests/{id}: cancels a pending request.
func (h *WSO2CloudRequestHandler) DeleteWSO2CloudRequest(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), r.PathValue("id")); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ClaimWSO2CloudRequest handles POST /wso2-cloud-requests/{id}/claim: holds a pending request while the CSM backend
// applies its approval in WSO2 Cloud, so it cannot be rejected or cancelled half-way.
func (h *WSO2CloudRequestHandler) ClaimWSO2CloudRequest(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Claim(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// ReleaseWSO2CloudRequestClaim handles DELETE /wso2-cloud-requests/{id}/claim: drops the caller's claim after an
// approval could not be applied.
func (h *WSO2CloudRequestHandler) ReleaseWSO2CloudRequestClaim(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.ReleaseClaim(r.Context(), r.PathValue("id")); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetWSO2CloudOrganizationSalesforce handles GET /wso2-cloud/organizations/{orgId}/salesforce: the org's
// Organization__c record and the account it is under, if any.
func (h *WSO2CloudRequestHandler) GetWSO2CloudOrganizationSalesforce(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.SalesforceOrganization(r.Context(), r.PathValue("orgId"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// GetWSO2CloudSalesforceAccount handles GET /wso2-cloud/salesforce-accounts/{accountId}: an Account and whether it
// has an active subscription.
func (h *WSO2CloudRequestHandler) GetWSO2CloudSalesforceAccount(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.SalesforceAccount(r.Context(), r.PathValue("accountId"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// GetWSO2CloudRequestSalesforceAccount handles GET /wso2-cloud-requests/{id}/salesforce-account: the account a
// customer upgrade names, read again from Salesforce.
func (h *WSO2CloudRequestHandler) GetWSO2CloudRequestSalesforceAccount(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.RequestSalesforceAccount(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// PutWSO2CloudRequestSalesforceLink handles PUT /wso2-cloud-requests/{id}/salesforce-link: links an approved
// customer upgrade's org to its account in Salesforce and answers the request with the outcome. Safe to repeat. The
// body ({"handle": ...}) may be left out.
func (h *WSO2CloudRequestHandler) PutWSO2CloudRequestSalesforceLink(w http.ResponseWriter, r *http.Request) {
	var req domain.LinkWSO2CloudSalesforceRequest
	if !decodeOptionalRequest(w, r, &req) {
		return
	}
	out, err := h.svc.LinkSalesforce(r.Context(), r.PathValue("id"), req.Handle)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}
