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

// ProductDiscussionContentHandler serves a product discussion's live GitHub content.
type ProductDiscussionContentHandler struct {
	svc service.ProductDiscussionContentService
}

// NewProductDiscussionContentHandler constructs a ProductDiscussionContentHandler.
func NewProductDiscussionContentHandler(svc service.ProductDiscussionContentService) *ProductDiscussionContentHandler {
	return &ProductDiscussionContentHandler{svc: svc}
}

// GetProductWorkItemContent handles GET /product-work-items/{id}/content. The body is
// never logged.
func (h *ProductDiscussionContentHandler) GetProductWorkItemContent(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.Content(r.Context(), r.PathValue("id"))
	if err != nil {
		writeProductDiscussionError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeProductDiscussionJSON(w, http.StatusOK, resp)
}
