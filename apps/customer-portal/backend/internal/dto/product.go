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

package dto

import (
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// ProductSummary is one item of the portal's response for POST /products/search.
type ProductSummary struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Class     *string `json:"class,omitempty"`
	CreatedOn *string `json:"createdOn,omitempty"`
	UpdatedOn *string `json:"updatedOn,omitempty"`
}

// SearchProductsResponse is the portal's response for POST /products/search
// and GET /products. TotalRecords (not Total) to match the frontend's
// shared pagination envelope.
type SearchProductsResponse struct {
	Products     []ProductSummary `json:"products"`
	TotalRecords int              `json:"totalRecords"`
	Limit        int              `json:"limit"`
	Offset       int              `json:"offset"`
	HasMore      bool             `json:"hasMore"`
}

// MapSearchProducts builds the portal response from entity-service's SearchProductsResponse.
func MapSearchProducts(r entity.SearchProductsResponse) SearchProductsResponse {
	items := make([]ProductSummary, 0, len(r.Products))
	for _, p := range r.Products {
		items = append(items, ProductSummary{
			ID:        p.ID,
			Name:      p.Name,
			Class:     p.Class,
			CreatedOn: p.CreatedOn,
			UpdatedOn: p.UpdatedOn,
		})
	}
	return SearchProductsResponse{
		Products:     items,
		TotalRecords: r.Total,
		Limit:        r.Limit,
		Offset:       r.Offset,
		HasMore:      r.HasMore,
	}
}

// normalizeProductClass folds a product class value into one comparable
// form: trimmed, lowercased, with spaces rewritten as underscores.
//
// The two sides of this comparison speak different dialects of the same
// value. The frontend sends the portal's own enum ("product_model" —
// PRODUCT_CLASS in the webapp's productConstants.ts, matching the Ballerina
// backend's entity:ProductClass), because the Ballerina backend's upstream
// accepted that spelling as a server-side filter. entity-service instead
// passes ServiceNow's display label straight through ("Product Model").
// Case-insensitive comparison alone never bridged the space/underscore
// difference, so GET /products?class=product_model filtered out every item
// on the page and returned `"products": []` alongside a non-zero
// totalRecords.
func normalizeProductClass(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "_")
}

// postgresProductClasses are entity-service's own Postgres-backed product
// classes (domain.ProductClass in entity-service/internal/domain/entity.go,
// validated by product_service.go's validProductClass) — "software"/
// "service", a real product category, unrelated to ServiceNow's
// product_model/software_model/service_model row-granularity distinction
// (see defaultSNProductClass's own doc comment in entity-service's
// sn_product_service.go: product_model means "one row per distinct
// product", as opposed to one row per product *version*). The Postgres
// products table already stores one row per distinct product regardless of
// software/service (product_service.go's own doc comment says so), so
// every Postgres-sourced product is already "product_model"-shaped no
// matter which of these two classes it carries.
var postgresProductClasses = map[string]bool{
	"software": true,
	"service":  true,
}

// FilterProductsByClass keeps only products whose Class matches want, compared
// through normalizeProductClass so the frontend's enum spelling and
// ServiceNow's display label resolve to the same value. Applied after
// MapSearchProducts since entity-service can't filter by class server-side
// (see GetProductsRequest's doc comment).
// This is necessarily best-effort: TotalRecords/HasMore still describe
// entity-service's unfiltered page, since entity-service computed pagination
// before this backend ever saw (or could exclude) an off-class item — a
// page can come back with fewer than Limit on-class items even when more
// exist on a later page. A product with no Class at all (nil) never
// matches, so it's excluded rather than kept as "unknown".
//
// A Postgres-sourced product's Class ("software"/"service") never literally
// equals the frontend's "product_model" — the only value it ever sends (see
// PRODUCT_CLASS in the webapp's productConstants.ts) — because those are two
// different axes: ServiceNow's product_model/software_model/service_model is
// row-granularity, Postgres's software/service is a real category. Without
// the postgresProductClasses fallback below, GET /products?class=product_model
// always returned zero products on the Postgres data source, since plain
// normalized equality could never match. A Postgres product is always
// product-level (see postgresProductClasses' own doc comment), so a
// "product_model" request matches any product whose Class is a known
// Postgres class, on top of the existing literal/ServiceNow-label match.
func FilterProductsByClass(r SearchProductsResponse, want string) SearchProductsResponse {
	if want == "" {
		return r
	}
	normalizedWant := normalizeProductClass(want)
	filtered := make([]ProductSummary, 0, len(r.Products))
	for _, p := range r.Products {
		if productClassMatches(p.Class, normalizedWant) {
			filtered = append(filtered, p)
		}
	}
	r.Products = filtered
	return r
}

// productClassMatches is FilterProductsByClass' per-item rule: a nil class
// never matches; otherwise the normalized class equals normalizedWant, or
// normalizedWant is "product_model" and the class is a Postgres class.
func productClassMatches(class *string, normalizedWant string) bool {
	if class == nil {
		return false
	}
	normalizedClass := normalizeProductClass(*class)
	if normalizedClass == normalizedWant {
		return true
	}
	return normalizedWant == "product_model" && postgresProductClasses[normalizedClass]
}

// customerProductClassSoftware is the only product class a customer may see
// or pick. Cloud/service products are added by the support team, never by a
// customer, so "service" is not customer-visible; neither is "internal_app"
// (internal applications, which carry no versions).
const customerProductClassSoftware = "software"

// IsCustomerVisibleProductClass reports whether a product with this class may
// be shown to a customer: only a software product. A nil class is not visible.
func IsCustomerVisibleProductClass(class *string) bool {
	return class != nil && normalizeProductClass(*class) == customerProductClassSoftware
}

// ValidateRequestedProductClass checks a client-supplied class hint. It
// accepts "" (no hint), "product_model" (the portal's own hint, meaning
// software) or "software", in any casing, and rejects everything else,
// including "service" and "internal_app", so a tampered value can never widen
// the result.
func ValidateRequestedProductClass(want string) bool {
	return CustomerProductClasses(want) != nil
}

// CustomerProductClasses maps a client class hint to the entity-service
// classes to request. An empty hint, "product_model" and "software" all mean
// software, the only customer-visible class; any other value (service and
// internal_app included) yields nil, meaning nothing visible matches.
func CustomerProductClasses(want string) []string {
	switch normalizeProductClass(want) {
	case "", "product_model", customerProductClassSoftware:
		return []string{customerProductClassSoftware}
	}
	return nil
}

// SearchProductsRequestBody is the portal's request for POST /products/search.
// Class is an optional hint: product_model and software both mean software,
// the only customer-visible class; any other value is rejected.
type SearchProductsRequestBody struct {
	Pagination  *entity.Pagination `json:"pagination"`
	SearchQuery string             `json:"searchQuery"`
	Class       string             `json:"class"`
}

// ProductVersionSummary is one item of the portal's response for
// POST /products/{id}/versions/search. Deliberately excludes entity-service's
// ProductID — already known from the request path, redundant here.
type ProductVersionSummary struct {
	ID                             string  `json:"id"`
	Version                        string  `json:"version"`
	CurrentSupportStatus           *string `json:"currentSupportStatus,omitempty"`
	ReleaseDate                    *string `json:"releaseDate,omitempty"`
	SupportEOLDate                 *string `json:"supportEolDate,omitempty"`
	EarliestPossibleSupportEOLDate *string `json:"earliestPossibleSupportEolDate,omitempty"`
	// DeploymentProfile tells apart version rows that share Version (e.g. the
	// "API Control Plane" and "Traffic Manager" records of one release).
	DeploymentProfile *string `json:"deploymentProfile,omitempty"`
	CreatedOn         *string `json:"createdOn,omitempty"`
	UpdatedOn         *string `json:"updatedOn,omitempty"`
}

// SearchProductVersionsResponse is the portal's response for
// POST /products/{id}/versions/search — Versions (not ProductVersions) and
// TotalRecords (not Total) to match the frontend's own
// ProductVersionsSearchResponse type (apps/customer-portal/webapp/src/
// features/project-details/types/products.ts).
type SearchProductVersionsResponse struct {
	Versions     []ProductVersionSummary `json:"versions"`
	TotalRecords int                     `json:"totalRecords"`
	Limit        int                     `json:"limit"`
	Offset       int                     `json:"offset"`
	HasMore      bool                    `json:"hasMore"`
}

// MapSearchProductVersions builds the portal response from entity-service's SearchProductVersionsResponse.
func MapSearchProductVersions(r entity.SearchProductVersionsResponse) SearchProductVersionsResponse {
	items := make([]ProductVersionSummary, 0, len(r.ProductVersions))
	for _, v := range r.ProductVersions {
		items = append(items, ProductVersionSummary{
			ID:                             v.ID,
			Version:                        v.Version,
			CurrentSupportStatus:           v.CurrentSupportStatus,
			ReleaseDate:                    v.ReleaseDate,
			SupportEOLDate:                 v.SupportEOLDate,
			EarliestPossibleSupportEOLDate: v.EarliestPossibleSupportEOLDate,
			DeploymentProfile:              v.DeploymentProfile,
			CreatedOn:                      v.CreatedOn,
			UpdatedOn:                      v.UpdatedOn,
		})
	}
	return SearchProductVersionsResponse{
		Versions:     items,
		TotalRecords: r.Total,
		Limit:        r.Limit,
		Offset:       r.Offset,
		HasMore:      r.HasMore,
	}
}
