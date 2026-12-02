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

package productapi

import (
	"net/http"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-integration-service/internal/middleware"
)

// BasePath is where the CSM Product API is served on this service. The Choreo
// endpoint "product-api" (.choreo/component.yaml) names it as its basePath,
// so a consumer sees the product paths right after the API's context, e.g.
// <context>/products/support-matrix.
//
// The prefix keeps the CSM Product API's own paths (/products, /products/{id},
// /products/search, ...) apart from the integration API's routes on the same
// mux (POST /products/search and others), so neither API can shadow the other.
const BasePath = "/product-api"

// RequestBudget bounds a whole CSM Product API request, every upstream call
// included (see middleware.Deadline). It stays below http.Server.WriteTimeout
// (30s), so a slow entity-service answers 503 rather than a cut-off body.
const RequestBudget = 20 * time.Second

// Mount registers the CSM Product API under BasePath on mux. Only this subtree
// gets RequestBudget; the integration API's routes are unchanged.
func Mount(mux *http.ServeMux, h *ProductAPIHandler, budget time.Duration) {
	sub := http.NewServeMux()
	h.RegisterRoutes(sub)
	mux.Handle(BasePath+"/", http.StripPrefix(BasePath, middleware.Deadline(budget, sub)))
}
