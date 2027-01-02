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

package domain

import (
	"encoding/json"
	"time"
)

// DeployedProduct represents a product (and optional version) associated with a deployment.
type DeployedProduct struct {
	ID               string    `json:"id"`
	DeploymentID     string    `json:"deploymentId"`
	ProductID        string    `json:"productId"`
	ProductVersionID *string   `json:"productVersionId"`
	CreatedOn        time.Time `json:"createdOn"`
	UpdatedOn        time.Time `json:"updatedOn"`
}

// DeployedProductVersionRef is the version sub-object in a DeployedProductView.
type DeployedProductVersionRef struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	ReleasedDate   *time.Time `json:"releasedDate"`
	SupportEoLDate *time.Time `json:"supportEoLDate"`
	// DeploymentProfile is product_version.deployment_profile (e.g. "All In
	// One", "API Control Plane"); null when the version has none. Several
	// version rows can share a Name and differ only by this, so without it a
	// caller cannot tell which of them a deployed product points at.
	// Postgres data source only -- the ServiceNow version record carries no
	// profile, so it stays null there.
	DeploymentProfile *string `json:"deploymentProfile"`
}

// DeployedProductView is the enriched search result for a deployed product.
// It embeds deployment, product, and version as named refs and uses createdOn/updatedOn naming.
// Category is a lower-case code ("ms", "pc", "pdp", ...) on every data source, matching
// SearchDeployedProductsRequest.ProductCategories and the project metadata's product
// category lists.
type DeployedProductView struct {
	ID         string                     `json:"id"`
	Deployment EntityRef                  `json:"deployment"`
	Product    ProductRef                 `json:"product"`
	Version    *DeployedProductVersionRef `json:"version"`
	Cores      *int                       `json:"cores"`
	TPS        *float64                   `json:"tps"`
	Category   *string                    `json:"category"`
	// ProjectSfID is the Salesforce id of the deployed product's project
	// (deployed_product.project_id); null when it has none or the data source
	// does not carry it.
	ProjectSfID *string `json:"projectSfId"`
	// Active reports whether the deployed product is active (a missing value in
	// the database counts as active); null when the data source does not say.
	Active *bool `json:"active"`
	// Description is the customer's own free-text note about this deployed
	// product. It is editable through the update endpoint, so it has to be
	// readable here too — otherwise a client cannot show the current value
	// before changing it.
	Description *string `json:"description"`
	// Updates is the deployed product's update-level history, most-recent-first as
	// returned by the backing data source. Nil/empty when none have been recorded.
	Updates   []ProductUpdateEntry `json:"updates"`
	CreatedOn time.Time            `json:"createdOn"`
	UpdatedOn time.Time            `json:"updatedOn"`
	// DeploymentType is the type of the deployment this deployed product belongs
	// to, nil when the deployment has none or the data source does not say. It
	// is not a field of its own on the wire: MarshalJSON nests it in "deployment".
	DeploymentType *DeploymentType `json:"-"`
}

// MarshalJSON writes the deployment as {id, name, type}: EntityRef alone has no
// room for the deployment type, and widening that shared type would touch every
// endpoint that uses it. type is null when DeploymentType is nil.
func (v DeployedProductView) MarshalJSON() ([]byte, error) {
	type plain DeployedProductView // no MarshalJSON, so this does not recurse
	return json.Marshal(struct {
		plain
		// Deployment shadows plain.Deployment (same JSON name, shallower depth).
		Deployment struct {
			EntityRef
			Type *DeploymentType `json:"type"`
		} `json:"deployment"`
	}{
		plain: plain(v),
		Deployment: struct {
			EntityRef
			Type *DeploymentType `json:"type"`
		}{EntityRef: v.Deployment, Type: v.DeploymentType},
	})
}

// ProductRef is a reference to a product, carrying the short key ServiceNow
// holds alongside the display name.
//
// It exists rather than reusing EntityRef because Abbreviation is the only
// identifier the product-updates catalogue understands: that service keys its
// update levels as "wso2am"/"wso2is"/"wso2mi", while Name is the display form
// ("WSO2 API Manager"). Without this field a caller has no way to look up a
// deployed product's update levels, since the two vocabularies share nothing.
//
// It is the same key ServiceNow matches on in cmdb_software_product_model, so
// it is the product's identity rather than a convenience alias.
type ProductRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Abbreviation is product.code on the Postgres data source (e.g. "wso2am"
	// for "WSO2 API Manager") -- the exact vocabulary this field's own doc
	// comment above describes the product-updates catalogue keying on.
	Abbreviation *string `json:"abbreviation,omitempty"`
}

// ProductUpdateEntry records a single update-level change applied to a deployed product
// (e.g. a patch or upgrade applied to the running instance).
type ProductUpdateEntry struct {
	UpdateLevel int `json:"updateLevel"`
	// Date is a date-only "YYYY-MM-DD" string, matching the backing data source's wire format.
	Date string `json:"date"`
	// Details is optional free-text describing the update.
	Details *string `json:"details"`
}

// SearchDeployedProductsRequest is the input for a deployed-product search operation.
// DeploymentIDs scopes results to the given deployments. ProductCategories, when non-empty,
// additionally filters results to deployed products in one of the given categories (e.g.
// "pdp"); it is optional and combines with DeploymentIDs rather than replacing it.
type SearchDeployedProductsRequest struct {
	Pagination        Pagination `json:"pagination"`
	DeploymentIDs     []string   `json:"deploymentIds"`
	ProductCategories []string   `json:"productCategories,omitempty"`
	// ProjectSfIDs restricts results to deployed products of the projects whose
	// Salesforce id is any of the given values (deployed_product.project_id),
	// exact and case-sensitive, combining (AND) with DeploymentIDs. Postgres
	// data source only.
	ProjectSfIDs []string `json:"projectSfIds,omitempty"`
	// Active filters on the deployed product's active state. Omitted (or true)
	// returns active deployed products only -- the default; false returns
	// deactivated ones only. A missing value in the database counts as active.
	// Postgres data source only.
	Active *bool `json:"active,omitempty"`
}

// SearchDeployedProductsResponse is the paginated result of a deployed-product search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchDeployedProductsResponse struct {
	DeployedProducts []DeployedProductView `json:"deployedProducts"`
	Total            int                   `json:"total"`
	Limit            int                   `json:"limit"`
	Offset           int                   `json:"offset"`
	HasMore          bool                  `json:"hasMore"`
}

// SearchProjectsByProductVersionRequest resolves which projects are running a
// given product version — the reverse of SearchDeployedProductsRequest's own
// DeploymentIDs filter, which starts from already-known deployments rather
// than a product/version. Needed for EOL/product-version-targeted
// announcements: there is no existing query path from "product X, version Y"
// back to the projects running it. Postgres resolves it directly via
// deployed_product.project_id (migration 0019's FK straight to project).
//
// The result is always restricted to projects eligible for an announcement
// at all (excluding Restricted/Suspended closure states and Cloud Support/
// Cloud Evaluation Support subscriptions) — this is not a caller-supplied
// filter. It mirrors the real ServiceNow flow this replaces ("DRY RUN -
// Create [EOL] Product Announcements"), whose own first step applies this
// exact same exclusion unconditionally, with no way for whoever triggers
// the flow to opt out of it. See SearchProjectsByProductVersion's own doc
// comment in the service layer for how it's applied.
type SearchProjectsByProductVersionRequest struct {
	Pagination       Pagination `json:"pagination"`
	ProductID        string     `json:"productId"`
	ProductVersionID string     `json:"productVersionId"`
}

// SearchProjectsByProductVersionResponse is the paginated result. Each
// project is only {id, name} — the deployment-to-project join this resolves
// from only ever carries that much. A caller needing key/account/tier for
// display can resolve those separately per project id via
// SearchProjectsRequest/GetProjectByID; enriching them here would require a
// second, more expensive call per result.
type SearchProjectsByProductVersionResponse struct {
	Projects []EntityRef `json:"projects"`
	Total    int         `json:"total"`
	Limit    int         `json:"limit"`
	Offset   int         `json:"offset"`
	HasMore  bool        `json:"hasMore"`
}

// CreateDeployedProductRequest is the input for POST /deployed-products.
// ProjectID, DeploymentID and ProductID are required. VersionID is required
// except for an INTERNAL_APP product (empty) and a SERVICE product in a Cloud
// Support or Cloud Evaluation Support project (optional: empty, or a version of
// the product).
type CreateDeployedProductRequest struct {
	ProjectID    string   `json:"projectId"`
	DeploymentID string   `json:"deploymentId"`
	ProductID    string   `json:"productId"`
	VersionID    string   `json:"versionId"`
	Cores        *int     `json:"cores"`
	TPS          *float64 `json:"tps"`
	Description  *string  `json:"description"`
	// Category is one of the lower-case deployed_product_category_enum codes
	// ("pdp", "ms", "ps", "cl", "pc" -- same vocabulary as
	// SearchDeployedProductsRequest.ProductCategories), optional.
	Category *string `json:"category,omitempty"`
}

// CreateDeployedProductResponse is the response for POST /deployed-products.
type CreateDeployedProductResponse struct {
	Message         string                 `json:"message"`
	DeployedProduct CreatedDeployedProduct `json:"deployedProduct"`
}

// CreatedDeployedProduct carries the key fields of a newly created deployed product.
type CreatedDeployedProduct struct {
	ID        string    `json:"id"`
	CreatedOn time.Time `json:"createdOn"`
	CreatedBy string    `json:"createdBy"`
}

// UpdateDeployedProductRequest is the input for PATCH /deployed-products/{id}.
// Either detail fields (Cores, TPS, Description, Updates) or Active=false must be provided,
// but not both.
// Description uses json.RawMessage to preserve three states: nil/empty = omit, "null" = clear, `"value"` = set.
// DeploymentID, when provided, scopes the update: the deployed product must belong to that
// deployment or the operation returns a NotFoundError.
// Updates, when non-nil, replaces the deployed product's entire update-history array (the
// backing data source has whole-array replace semantics: the caller fetches the current
// array, mutates it client-side, and PATCHes the full array back).
type UpdateDeployedProductRequest struct {
	ID           string               `json:"-"`
	DeploymentID *string              `json:"deploymentId,omitempty"`
	Cores        *int                 `json:"cores"`
	TPS          *float64             `json:"tps"`
	Description  json.RawMessage      `json:"description,omitempty"`
	Updates      []ProductUpdateEntry `json:"updates,omitempty"`
	Active       *bool                `json:"active"`
	// Category -- see CreateDeployedProductRequest.Category's own doc comment
	// for the vocabulary.
	Category *string `json:"category,omitempty"`
}

// UpdateDeployedProductResponse is the response for PATCH /deployed-products/{id}.
type UpdateDeployedProductResponse struct {
	Message         string                 `json:"message"`
	DeployedProduct UpdatedDeployedProduct `json:"deployedProduct"`
}

// UpdatedDeployedProduct carries the fields that may change after an update.
type UpdatedDeployedProduct struct {
	ID        string    `json:"id"`
	UpdatedOn time.Time `json:"updatedOn"`
	UpdatedBy string    `json:"updatedBy"`
	// Updates echoes back the deployed product's update-history array as it stands
	// after the write, when the backing data source returns it. Nil when the write
	// did not touch Updates and the data source omits it from the response.
	Updates []ProductUpdateEntry `json:"updates,omitempty"`
}

// --- deployed product metrics ---

// DeployedProductMetricsRequest is the request body for
// POST /deployed-products/{id}/metrics/search. All fields are required;
// StartDate/EndDate use YYYY-MM-DD format, must be strictly ordered, and must
// not span more than one year (see validateDateRange in the service layer).
type DeployedProductMetricsRequest struct {
	DeploymentID string `json:"deploymentId"`
	StartDate    string `json:"startDate"`
	EndDate      string `json:"endDate"`
}

// DeployedProductMetricsInstance is a single instance's contribution to a
// metrics chart entry.
type DeployedProductMetricsInstance struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Cores int    `json:"cores"`
}

// DeployedProductMetricsChartEntry is one date's worth of core-count data.
type DeployedProductMetricsChartEntry struct {
	Date          string                           `json:"date"`
	InstanceCount int                              `json:"instanceCount"`
	TotalCores    int                              `json:"totalCores"`
	MinCores      int                              `json:"minCores"`
	MaxCores      int                              `json:"maxCores"`
	AvgCores      float64                          `json:"avgCores"`
	Instances     []DeployedProductMetricsInstance `json:"instances"`
}

// DeployedProductMetricsDateRange is the queried date range echoed back in a summary.
type DeployedProductMetricsDateRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// DeployedProductInstanceCountStats is how many instances reported per day
// over the queried range: the lowest, highest and mean (rounded to a whole
// instance) of the chart's daily instanceCount values.
type DeployedProductInstanceCountStats struct {
	Min int `json:"min"`
	Max int `json:"max"`
	Avg int `json:"avg"`
}

// DeployedProductMetricsSummary is the summary statistics for a metrics query.
// The core figures are per instance per day, the same basis as the chart's
// avgCores series. InstanceCount is nil when no day has a reading.
type DeployedProductMetricsSummary struct {
	DateRange      DeployedProductMetricsDateRange    `json:"dateRange"`
	TotalInstances int                                `json:"totalInstances"`
	MinCores       *int                               `json:"minCores"`
	MaxCores       *int                               `json:"maxCores"`
	AvgCores       *float64                           `json:"avgCores"`
	InstanceCount  *DeployedProductInstanceCountStats `json:"instanceCount"`
}

// DeployedProductMetricsResponse is the response for
// POST /deployed-products/{id}/metrics/search.
type DeployedProductMetricsResponse struct {
	DeployedProduct ReferenceTableItem                 `json:"deployedProduct"`
	Summary         DeployedProductMetricsSummary      `json:"summary"`
	ChartData       []DeployedProductMetricsChartEntry `json:"chartData"`
}

// DeployedProductUsageCountsRequest is the request body for
// POST /deployed-products/{id}/metrics/usage-counts/search. Same shape and
// date-range validation as DeployedProductMetricsRequest.
type DeployedProductUsageCountsRequest struct {
	DeployedProductMetricsRequest
}

// UsageCountInstance is a single instance's contribution to a usage-count entry.
type UsageCountInstance struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// UsageCountEntry is one count type's aggregated value on a single date.
type UsageCountEntry struct {
	Value       float64              `json:"value"`
	Aggregation string               `json:"aggregation"`
	Instances   []UsageCountInstance `json:"instances"`
}

// DeployedProductUsageCountsChartEntry is one date's worth of usage-count
// data. Counts is keyed by count-type name — ServiceNow defines an open set
// of count types, not a fixed enum, so this stays a map rather than a struct.
type DeployedProductUsageCountsChartEntry struct {
	Date   string                     `json:"date"`
	Counts map[string]UsageCountEntry `json:"counts"`
}

// CountTypeAggregation is the summary statistics for a single count type over
// the queried date range. Min, Max and Avg are over single instance-day
// readings. Headline is the one number a portal shows for the count type, so
// no portal picks among them itself: Min or Avg when Aggregation names one of
// them, otherwise Max.
type CountTypeAggregation struct {
	Aggregation string  `json:"aggregation"`
	Min         float64 `json:"min"`
	Max         float64 `json:"max"`
	Avg         float64 `json:"avg"`
	Headline    float64 `json:"headline"`
}

// DeployedProductUsageCountsSummary is the summary statistics for a
// usage-counts query. CountTypes is keyed by count-type name, same rationale
// as DeployedProductUsageCountsChartEntry.Counts.
type DeployedProductUsageCountsSummary struct {
	DateRange  DeployedProductMetricsDateRange `json:"dateRange"`
	CountTypes map[string]CountTypeAggregation `json:"countTypes"`
}

// DeployedProductUsageCountsResponse is the response for
// POST /deployed-products/{id}/metrics/usage-counts/search.
type DeployedProductUsageCountsResponse struct {
	DeployedProduct ReferenceTableItem                     `json:"deployedProduct"`
	Summary         DeployedProductUsageCountsSummary      `json:"summary"`
	ChartData       []DeployedProductUsageCountsChartEntry `json:"chartData"`
}
