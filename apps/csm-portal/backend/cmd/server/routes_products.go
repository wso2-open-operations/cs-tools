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

package main

import (
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// registerUpdatesRoutes registers the product update level routes.
func registerUpdatesRoutes(route routeFunc, updatesHandler *handler.UpdatesHandler) {
	route("GET /updates/product-update-levels", handler.PermViewUpdates, updatesHandler.GetProductUpdateLevels)
	route("POST /updates/levels/search", handler.PermViewUpdates, updatesHandler.SearchUpdatesBetweenUpdateLevels)
}

// registerProductRoutes registers the product and product catalogue routes.
func registerProductRoutes(
	route routeFunc,
	productHandler *handler.ProductHandler,
	productCatalogHandler *handler.ProductCatalogHandler,
) {
	route("POST /products/search", handler.PermView, productHandler.SearchProducts)
	route("GET /products/github-repo", handler.PermView, productHandler.GetProductRepoMapping)
	route("POST /products/{id}/versions/search", handler.PermView, productHandler.SearchProductVersions)
	// Product catalogue (the data behind the public Support Matrix and Release
	// Matrix), served by entity-service's products API under the same paths:
	// reads are PermView; writes (applied at once) are PermManageProductCatalog,
	// checked here only (entity-service does not check the role again).
	route("GET /products/{id}", handler.PermView, productCatalogHandler.GetProduct)
	route("POST /products", handler.PermManageProductCatalog, productCatalogHandler.CreateProduct)
	route("PATCH /products/{id}", handler.PermManageProductCatalog, productCatalogHandler.UpdateProduct)
	route("POST /products/{id}/versions", handler.PermManageProductCatalog, productCatalogHandler.CreateProductVersions)
	route("POST /product-versions/search", handler.PermView, productCatalogHandler.SearchAllProductVersions)
	route("GET /product-versions/{id}", handler.PermView, productCatalogHandler.GetProductVersion)
	route("PATCH /product-versions/{id}", handler.PermManageProductCatalog, productCatalogHandler.UpdateProductVersion)
	route("POST /product-versions/{id}/retire", handler.PermManageProductCatalog, productCatalogHandler.RetireProductVersion)
	route("GET /release-lines", handler.PermView, productCatalogHandler.ListReleaseLines)
	route("POST /release-lines", handler.PermManageProductCatalog, productCatalogHandler.CreateReleaseLine)
	route("PATCH /release-lines/{id}", handler.PermManageProductCatalog, productCatalogHandler.UpdateReleaseLine)
	route("POST /release-lines/{id}/retire", handler.PermManageProductCatalog, productCatalogHandler.RetireReleaseLine)
	route("GET /carbon-platform-history", handler.PermView, productCatalogHandler.ListCarbonPlatformHistory)
	route("GET /carbon-kernel-releases", handler.PermView, productCatalogHandler.ListCarbonKernelReleases)
}

// registerDeploymentRoutes registers the deployment and deployed product routes.
func registerDeploymentRoutes(route routeFunc, deploymentHandler *handler.DeploymentHandler) {
	route("POST /deployments", handler.PermWrite, deploymentHandler.PostDeployment)
	route("POST /deployments/search", handler.PermView, deploymentHandler.SearchDeployments)
	route("PATCH /deployments/{id}", handler.PermWrite, deploymentHandler.PatchDeployment)
	route("PUT /deployments/{id}/air-gapped", handler.PermWrite, deploymentHandler.SetDeploymentAirGapped)
	route("POST /deployments/{id}/products", handler.PermWrite, deploymentHandler.PostDeployedProduct)
	route("POST /deployments/{id}/products/search", handler.PermView, deploymentHandler.SearchDeployedProducts)
	route("PATCH /deployments/{deploymentId}/products/{productId}", handler.PermWrite, deploymentHandler.PatchDeployedProduct)
	route("POST /deployed-products/projects/search", handler.PermView, deploymentHandler.SearchProjectsByProductVersion)
}

// registerProductVulnerabilityRoutes registers the product vulnerability reads.
func registerProductVulnerabilityRoutes(
	route routeFunc,
	productVulnerabilityHandler *handler.ProductVulnerabilityHandler,
) {
	route("POST /products/vulnerabilities/search", handler.PermViewSecurityCenter, productVulnerabilityHandler.SearchProductVulnerabilities)
	route("GET /products/vulnerabilities/meta", handler.PermViewSecurityCenter, productVulnerabilityHandler.GetVulnerabilityMeta)
	route("GET /products/vulnerabilities/{id}", handler.PermViewSecurityCenter, productVulnerabilityHandler.GetProductVulnerability)
}
