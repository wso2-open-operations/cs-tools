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

// AccountHandler handles HTTP requests for the account resource.
type AccountHandler struct {
	svc service.AccountService
}

// NewAccountHandler constructs an AccountHandler with the given service.
func NewAccountHandler(svc service.AccountService) *AccountHandler {
	return &AccountHandler{svc: svc}
}

// SearchAccounts handles POST /accounts/search.
func (h *AccountHandler) SearchAccounts(w http.ResponseWriter, r *http.Request) {
	var req domain.SearchAccountsRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.SearchAccounts(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// GetAccount handles GET /accounts/{id}.
func (h *AccountHandler) GetAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	account, err := h.svc.GetAccountByID(r.Context(), id)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(account)
}

// GetAccountHealthDetail handles GET /accounts/{id}/health-detail.
func (h *AccountHandler) GetAccountHealthDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := h.svc.GetAccountHealthDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(detail)
}

// PatchAccountTeams handles PATCH /accounts/{id}, setting the account's CRE
// and/or SRE team and, from the CSM portal backend only, its AI tool setting
// (the service refuses any other caller that sends isAiUseEnabled). Accepts
// creTeamId, sreTeamId and isAiUseEnabled in any combination; at least one
// is required.
func (h *AccountHandler) PatchAccountTeams(w http.ResponseWriter, r *http.Request) {
	var req domain.UpdateAccountTeamsRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	account, err := h.svc.UpdateAccountTeams(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(account)
}

// CreateAccount handles POST /accounts.
func (h *AccountHandler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateAccountRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	account, err := h.svc.CreateAccount(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(account)
}

// CreateAccountProject handles POST /accounts/{id}/projects.
func (h *AccountHandler) CreateAccountProject(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateAccountProjectRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	project, err := h.svc.CreateAccountProject(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(project)
}

// AccountContactHandler handles HTTP requests for account contacts.
type AccountContactHandler struct {
	svc service.AccountContactService
}

// NewAccountContactHandler constructs an AccountContactHandler with the given service.
func NewAccountContactHandler(svc service.AccountContactService) *AccountContactHandler {
	return &AccountContactHandler{svc: svc}
}

// SearchAccountContacts handles POST /accounts/{id}/contacts/search.
func (h *AccountContactHandler) SearchAccountContacts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req domain.SearchAccountContactsRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.SearchAccountContacts(r.Context(), id, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
