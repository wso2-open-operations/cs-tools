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

package server

import (
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// registerProductRoutes registers the product catalogue, product search, product
// repository mapping and product vulnerability routes.
func registerProductRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db                          = d.db
		accessSvc                   = d.accessSvc
		productCatalogHandler       = d.productCatalogHandler
		productHandler              = d.productHandler
		productVersionHandler       = d.productVersionHandler
		productVulnerabilityHandler = d.productVulnerabilityHandler
	)

	if productCatalogHandler != nil {
		// The rest of the products API: the catalogue.
		mux.HandleFunc("GET /products/{id}", productCatalogHandler.GetProduct)
		mux.HandleFunc("POST /products", productCatalogHandler.CreateProduct)
		mux.HandleFunc("PATCH /products/{id}", productCatalogHandler.UpdateProduct)
		mux.HandleFunc("POST /products/{id}/versions", productCatalogHandler.CreateProductVersions)
		mux.HandleFunc("POST /product-versions/search", productCatalogHandler.SearchAllProductVersions)
		mux.HandleFunc("GET /product-versions/{id}", productCatalogHandler.GetProductVersion)
		mux.HandleFunc("PATCH /product-versions/{id}", productCatalogHandler.UpdateProductVersion)
		mux.HandleFunc("POST /product-versions/{id}/retire", productCatalogHandler.RetireProductVersion)
		mux.HandleFunc("GET /release-lines", productCatalogHandler.ListReleaseLines)
		mux.HandleFunc("POST /release-lines", productCatalogHandler.CreateReleaseLine)
		mux.HandleFunc("PATCH /release-lines/{id}", productCatalogHandler.UpdateReleaseLine)
		mux.HandleFunc("POST /release-lines/{id}/retire", productCatalogHandler.RetireReleaseLine)
		mux.HandleFunc("GET /carbon-platform-history", productCatalogHandler.ListCarbonPlatformHistory)
		mux.HandleFunc("GET /carbon-kernel-releases", productCatalogHandler.ListCarbonKernelReleases)
	}

	mux.HandleFunc("POST /products/search", productHandler.SearchProducts)
	mux.HandleFunc("POST /products/{id}/versions/search", productVersionHandler.SearchProductVersions)
	// The literal path does not collide with /products/{id}.
	if db != nil {
		productRepoMappingHandler := handler.NewProductRepoMappingHandler(
			service.NewProductRepoMappingService(repository.NewProductRepoMappingRepository(db))).WithInternalFieldsFor(accessSvc)
		mux.HandleFunc("GET /products/github-repo", productRepoMappingHandler.Get)
	}

	mux.HandleFunc("POST /products/vulnerabilities/search", productVulnerabilityHandler.SearchProductVulnerabilities)
	mux.HandleFunc("GET /products/vulnerabilities/{id}", productVulnerabilityHandler.GetProductVulnerability)
	mux.HandleFunc("GET /products/vulnerabilities/meta", productVulnerabilityHandler.GetVulnerabilityMeta)
	mux.HandleFunc("POST /products/vulnerabilities/sync", productVulnerabilityHandler.SyncProductVulnerabilities)
}
