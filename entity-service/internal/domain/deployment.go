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

import "time"

// DeploymentType classifies the environment role of a deployment.
type DeploymentType string

const (
	DeploymentTypePrimaryProduction DeploymentType = "primary_production"
	DeploymentTypeStaging           DeploymentType = "staging"
	DeploymentTypeQA                DeploymentType = "qa"
	DeploymentTypeStress            DeploymentType = "stress"
	DeploymentTypeUAT               DeploymentType = "uat"
	DeploymentTypeDevelopment       DeploymentType = "development"
)

// Deployment represents a project deployment environment as stored in the database.
type Deployment struct {
	ID          string         `json:"id"`
	ProjectID   string         `json:"projectId"`
	Name        string         `json:"name"`
	Type        DeploymentType `json:"type"`
	Description *string        `json:"description"`
	CreatedBy   string         `json:"createdBy"`
	CreatedOn   time.Time      `json:"createdOn"`
	UpdatedOn   time.Time      `json:"updatedOn"`
}

// DeploymentView is the enriched search result for a deployment. It embeds
// project as a named ref and uses createdOn/updatedOn naming.
type DeploymentView struct {
	ID          string         `json:"id"`
	Number      string         `json:"number"`
	Name        string         `json:"name"`
	Type        DeploymentType `json:"type"`
	Description *string        `json:"description"`
	URL         *string        `json:"url"`
	Project     EntityRef      `json:"project"`
	// ProjectSfID is the Salesforce id of the deployment's project; null when the
	// project has none (or the data source does not carry it).
	ProjectSfID *string `json:"projectSfId"`
	// Active reports whether the deployment is active; null when the data
	// source does not say.
	Active *bool `json:"active"`
	// AirGapped reports whether the deployment's products cannot reach WSO2, so
	// its licence file is issued to stop them publishing usage online; null when
	// the data source does not carry it (ServiceNow).
	AirGapped *bool     `json:"airGapped"`
	CreatedOn time.Time `json:"createdOn"`
	UpdatedOn time.Time `json:"updatedOn"`
	// DeployedProductCount is the number of deployed products in this
	// deployment, as reported by the upstream data source. Consumers rely on it
	// to tell whether a deployment has any products at all without a second
	// query — the customer portal's Usage & Metrics view filters on exactly
	// this. Matches the Ballerina entity-service's Deployment.deployedProductCount.
	DeployedProductCount int `json:"deployedProductCount"`
}

// SearchDeploymentsRequest is the input for a deployment search operation.
// All filter fields are optional. ProjectIDs scopes results to specific projects;
// DeploymentTypes filters by deployment type; SearchQuery is matched
// case-insensitively against name. IDs matches the deployment's own id
// directly -- added so a caller holding only a deployment id (no project
// context) can still resolve it, e.g. backend-v2's attachment authorization
// check for a deployment-referenced attachment.
type SearchDeploymentsRequest struct {
	Pagination      Pagination       `json:"pagination"`
	SearchQuery     string           `json:"searchQuery"`
	ProjectIDs      []string         `json:"projectIds"`
	DeploymentTypes []DeploymentType `json:"deploymentTypes"`
	IDs             []string         `json:"ids"`
	// Numbers matches deployments by their exact deployment number (e.g.
	// "DEP000002442"), the identifier an offline usage report carries.
	Numbers []string `json:"numbers,omitempty"`
	// IncludeInactive additively widens the result to also include deployments
	// with is_active = FALSE -- omitted/false reproduces today's exact
	// behavior for every existing caller (the permanent is_active = TRUE
	// filter in SearchDeployments's SQL). Added for the CSM portal backend's
	// customer-health EOL-product check, whose real ServiceNow script has no
	// such filter at all -- a deactivated deployment can still carry real EOL
	// product history that must count toward the risk flag.
	IncludeInactive bool `json:"includeInactive,omitempty"`
	// Active filters on the deployment's active state. Omitted (or true) returns
	// active deployments only -- the default; false returns deactivated ones
	// only. It cannot be combined with IncludeInactive: true (400), which widens
	// the result to both. Postgres data source only.
	Active *bool `json:"active,omitempty"`
	// ProjectSfIDs restricts results to deployments of the projects whose
	// Salesforce id is any of the given values, for callers that hold
	// Salesforce ids rather than project UUIDs. Matching is exact and
	// case-sensitive, and combines (AND) with ProjectIDs. Applied as a SQL
	// filter on the Postgres data source.
	ProjectSfIDs []string `json:"projectSfIds,omitempty"`
}

// SearchDeploymentsResponse is the paginated result of a deployment search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchDeploymentsResponse struct {
	Deployments []DeploymentView `json:"deployments"`
	Total       int              `json:"total"`
	Limit       int              `json:"limit"`
	Offset      int              `json:"offset"`
	HasMore     bool             `json:"hasMore"`
}

// CreateDeploymentRequest is the input for POST /deployments.
// All four fields are required. Type uses a pointer to distinguish an omitted field from a zero value.
type CreateDeploymentRequest struct {
	ProjectID   string          `json:"projectId"`
	Name        string          `json:"name"`
	Type        *DeploymentType `json:"type"`
	Description string          `json:"description"`
}

// CreateDeploymentResponse is the response for POST /deployments.
type CreateDeploymentResponse struct {
	Message    string            `json:"message"`
	Deployment CreatedDeployment `json:"deployment"`
}

// CreatedDeployment carries the key fields of a newly created deployment.
type CreatedDeployment struct {
	ID        string    `json:"id"`
	CreatedOn time.Time `json:"createdOn"`
	CreatedBy string    `json:"createdBy"`
}

// UpdateDeploymentRequest is the input for PATCH /deployments/{id}.
// Either detail fields (Name, Type, Description) or Active (to deactivate) must be provided,
// but not both groups in the same request. Active can only be set to false.
// Description uses a pointer-to-pointer to distinguish three states:
//   - nil outer pointer: field omitted — leave description unchanged
//   - non-nil outer, nil inner (*Description == nil): explicit null — clear the description
//   - non-nil outer, non-nil inner: set description to the given value
type UpdateDeploymentRequest struct {
	ID          string          `json:"-"`
	Name        *string         `json:"name"`
	Type        *DeploymentType `json:"type"`
	Description **string        `json:"description"`
	Active      *bool           `json:"active"`
}

// SetDeploymentAirGappedRequest is the body of PUT /deployments/{id}/air-gapped.
type SetDeploymentAirGappedRequest struct {
	AirGapped *bool `json:"airGapped"`
}

// DeploymentAirGapped is a deployment's air-gapped state after it was set.
type DeploymentAirGapped struct {
	ID        string    `json:"id"`
	Number    *string   `json:"number"`
	AirGapped bool      `json:"airGapped"`
	UpdatedOn time.Time `json:"updatedOn"`
	UpdatedBy string    `json:"updatedBy"`
}

// UpdateDeploymentResponse is the response for PATCH /deployments/{id}.
type UpdateDeploymentResponse struct {
	Message    string            `json:"message"`
	Deployment UpdatedDeployment `json:"deployment"`
}

// UpdatedDeployment carries the fields of a deployment that may change after an update.
type UpdatedDeployment struct {
	ID        string    `json:"id"`
	UpdatedOn time.Time `json:"updatedOn"`
	UpdatedBy string    `json:"updatedBy"`
}
