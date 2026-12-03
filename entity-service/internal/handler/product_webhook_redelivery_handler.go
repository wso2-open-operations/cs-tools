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

// ProductWebhookRedeliveryHandler serves POST /product-work-items/webhook-redeliveries
// (service credential only).
type ProductWebhookRedeliveryHandler struct {
	svc service.ProductWebhookRedeliveryService
}

// NewProductWebhookRedeliveryHandler constructs a ProductWebhookRedeliveryHandler.
func NewProductWebhookRedeliveryHandler(svc service.ProductWebhookRedeliveryService) *ProductWebhookRedeliveryHandler {
	return &ProductWebhookRedeliveryHandler{svc: svc}
}

// Redeliver handles POST /product-work-items/webhook-redeliveries. The route takes no
// request body.
func (h *ProductWebhookRedeliveryHandler) Redeliver(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.Redeliver(r.Context())
	if err != nil {
		writeProductDiscussionError(w, r, err)
		return
	}
	writeProductDiscussionJSON(w, http.StatusOK, resp)
}
