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

// ProductClass classifies a product as standalone software, a managed service or an internal application.
type ProductClass string

const (
	// ProductClassSoftware identifies installable or deployable software products.
	ProductClassSoftware ProductClass = "software"
	// ProductClassService identifies managed-service or SaaS products.
	ProductClassService ProductClass = "service"
	// ProductClassInternalApp identifies products that are internal applications.
	// They have no product versions.
	ProductClassInternalApp ProductClass = "internal_app"
)

// Product represents a WSO2 product entry as stored in the database.
type Product struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Class     ProductClass `json:"class"`
	CreatedOn time.Time    `json:"createdOn"`
	UpdatedOn time.Time    `json:"updatedOn"`

	// Product catalogue fields (migration 0270 onward). unit, businessUnit
	// and manufacturer are the lowercase enum values.
	Code         *string `json:"code"`
	Unit         *string `json:"unit"`
	BusinessUnit *string `json:"businessUnit"`
	Manufacturer *string `json:"manufacturer"`
	Description  *string `json:"description"`
	// VersionCount is the live (not retired) versions, RetiredVersionCount the
	// retired ones, ActiveVersionCount the live ones not discontinued.
	VersionCount        int `json:"versionCount"`
	RetiredVersionCount int `json:"retiredVersionCount"`
	ActiveVersionCount  int `json:"activeVersionCount"`
}

// SearchProductsRequest is the input for a product search operation.
// SearchQuery is matched case-insensitively against name. Class optionally
// restricts results to a single product class; the set of accepted values
// and the default applied when it is empty are set by the product service.
// Classes optionally restricts results to any of several product classes; it
// is applied in the query before pagination, so Total counts the filtered
// set. When both Class and Classes are set a product must satisfy both.
type SearchProductsRequest struct {
	Pagination  Pagination `json:"pagination"`
	SearchQuery string     `json:"searchQuery"`
	Class       string     `json:"class"`
	Classes     []string   `json:"classes,omitempty"`
}

// SearchProductsResponse is the paginated result of a product search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchProductsResponse struct {
	Products []Product `json:"products"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
	HasMore  bool      `json:"hasMore"`
}

// SupportStatus represents the lifecycle state of a product version.
type SupportStatus string

const (
	SupportStatusAvailable    SupportStatus = "available"
	SupportStatusExtended     SupportStatus = "extended"
	SupportStatusDeprecated   SupportStatus = "deprecated"
	SupportStatusDiscontinued SupportStatus = "discontinued"
)

// ProductVersion represents a versioned release of a software product.
// SupportEOLDate and EarliestPossibleSupportEOLDate are optional.
type ProductVersion struct {
	ID        string `json:"id"`
	ProductID string `json:"productId"`
	Version   string `json:"version"`
	// CurrentSupportStatus and ReleaseDate are null when the database has no
	// value; both columns are nullable.
	CurrentSupportStatus           *SupportStatus `json:"currentSupportStatus"`
	ReleaseDate                    *time.Time     `json:"releaseDate"`
	SupportEOLDate                 *time.Time     `json:"supportEolDate"`
	EarliestPossibleSupportEOLDate *time.Time     `json:"earliestPossibleSupportEolDate"`
	// DeploymentProfile is product_version.deployment_profile (e.g. "All In
	// One"); null when the version has none.
	DeploymentProfile *string   `json:"deploymentProfile"`
	CreatedOn         time.Time `json:"createdOn"`
	UpdatedOn         time.Time `json:"updatedOn"`

	// Product catalogue fields (migrations 0270-0272). The public feeds group
	// the live rows sharing PublicID into one listing.
	ProductName                string         `json:"productName"`
	ProductCode                *string        `json:"productCode"`
	SerialNumber               *string        `json:"serialNumber"`
	SupportEOLAnnouncementDate *time.Time     `json:"supportEolAnnouncementDate"`
	PublicID                   *int64         `json:"publicId"`
	PublicName                 *string        `json:"publicName"`
	PublicAbbreviation         *string        `json:"publicAbbreviation"`
	Description                *string        `json:"description"`
	IsPublic                   bool           `json:"isPublic"`
	ShowInSupportMatrix        bool           `json:"showInSupportMatrix"`
	Tags                       []string       `json:"tags"`
	ReleaseLinks               *string        `json:"releaseLinks"`
	LegacyStatus               bool           `json:"legacyStatus"`
	ReleaseLineID              *string        `json:"releaseLineId"`
	ReleaseLineName            *string        `json:"releaseLineName"`
	Carbon                     *CatalogCarbon `json:"carbon"`
	RetiredOn                  *time.Time     `json:"retiredOn"`
}

// SearchProductVersionsRequest is the input for a product version search operation.
// ProductID is populated from the URL path parameter and is not part of the JSON body.
// SearchQuery is optional and matched case-insensitively against the version string.
type SearchProductVersionsRequest struct {
	Pagination  Pagination `json:"pagination"`
	ProductID   string     `json:"-"`
	SearchQuery string     `json:"searchQuery"`
	// DeploymentProfile restricts results to versions with this deployment
	// profile (product_version.deployment_profile), matched case-insensitively.
	// Omitted (or empty) applies no profile filter and returns every profile.
	// Postgres data source only.
	DeploymentProfile *string `json:"deploymentProfile,omitempty"`
	// ExcludeRetired leaves out retired rows. Omitted (false) returns every
	// row, retired ones included, as before the catalogue existed.
	ExcludeRetired bool `json:"excludeRetired,omitempty"`
	// Feed (support-matrix or release-matrix) restricts to the live rows with
	// a public listing on that feed. Feed and PublicID apply to both version
	// searches (POST /product-versions/search and
	// POST /products/{id}/versions/search); the CSM Portal and
	// csm-integration-service's CSM Product API use them on the first.
	Feed string `json:"feed,omitempty"`
	// PublicID restricts to the rows of one public listing.
	PublicID *int64 `json:"publicId,omitempty"`
}

// SearchProductVersionsResponse is the paginated result of a product version search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchProductVersionsResponse struct {
	ProductVersions []ProductVersion `json:"productVersions"`
	Total           int              `json:"total"`
	Limit           int              `json:"limit"`
	Offset          int              `json:"offset"`
	HasMore         bool             `json:"hasMore"`
}

// VulnerabilityPriority is a string enum for the priority (severity) of a product vulnerability.
type VulnerabilityPriority string

const (
	VulnerabilityPriorityInfo     VulnerabilityPriority = "info"
	VulnerabilityPriorityLow      VulnerabilityPriority = "low"
	VulnerabilityPriorityMedium   VulnerabilityPriority = "medium"
	VulnerabilityPriorityHigh     VulnerabilityPriority = "high"
	VulnerabilityPriorityCritical VulnerabilityPriority = "critical"
	VulnerabilityPriorityUnknown  VulnerabilityPriority = "unknown"
)

// SearchProductVulnerabilitiesFilters holds optional filter fields for a vulnerability search.
type SearchProductVulnerabilitiesFilters struct {
	SearchQuery    string                 `json:"searchQuery,omitempty"`
	Priority       *VulnerabilityPriority `json:"priority,omitempty"`
	ProductName    string                 `json:"productName,omitempty"`
	ProductVersion string                 `json:"productVersion,omitempty"`
	// CveID matches one CVE exactly (case- and surrounding-whitespace-insensitive,
	// no wildcards), unlike SearchQuery's substring match. A blank value means
	// "not provided".
	CveID string `json:"cveId,omitempty"`
}

// SearchProductVulnerabilitiesRequest is the input for POST /products/vulnerabilities/search.
type SearchProductVulnerabilitiesRequest struct {
	Filters    *SearchProductVulnerabilitiesFilters `json:"filters,omitempty"`
	Pagination Pagination                           `json:"pagination"`
}

// ProductVulnerabilityView is the representation of a vulnerability returned in search results
// and as the single-item GET response.
type ProductVulnerabilityView struct {
	ID              string  `json:"id"`
	CveID           string  `json:"cveId"`
	VulnerabilityID string  `json:"vulnerabilityId"`
	Priority        string  `json:"priority"`
	ProductName     *string `json:"productName"`
	ProductVersion  *string `json:"productVersion"`
	ComponentName   string  `json:"componentName"`
	Version         string  `json:"version"`
	Type            string  `json:"type"`
	ComponentType   *string `json:"componentType"`
	UpdateLevel     *string `json:"updateLevel"`
	UseCase         *string `json:"useCase"`
	Justification   *string `json:"justification"`
	Resolution      *string `json:"resolution"`
}

// SearchProductVulnerabilitiesResponse is the paginated result of a vulnerability search.
type SearchProductVulnerabilitiesResponse struct {
	ProductVulnerabilities []ProductVulnerabilityView `json:"productVulnerabilities"`
	Total                  int                        `json:"total"`
	Limit                  int                        `json:"limit"`
	Offset                 int                        `json:"offset"`
}

// ProductVulnerabilitySyncItem is one entry submitted to a full-replace sync of product
// vulnerabilities. WSO2ID is the join key used to match this item against an existing
// record (the business_key column). ScannerName is accepted for wire compatibility but has
// no column in product_vulnerability and is not stored by the Postgres data source.
type ProductVulnerabilitySyncItem struct {
	WSO2ID                 string `json:"wso2Id"`
	ComponentName          string `json:"componentName"`
	ApprovedBySecurityTeam bool   `json:"approvedBySecurityTeam"`
	ComponentType          string `json:"componentType"`
	ComponentVersion       string `json:"componentVersion"`
	CVE                    string `json:"cve"`
	Justification          string `json:"justification"`
	ProductName            string `json:"productName"`
	ProductVersion         string `json:"productVersion"`
	Resolution             string `json:"resolution"`
	ScannerName            string `json:"scannerName"`
	Severity               any    `json:"severity"`
	UpdateLevel            string `json:"updateLevel"`
	UseCase                string `json:"useCase"`
	VulnerabilityID        string `json:"vulnerabilityId"`
	WSO2Resolution         string `json:"wso2Resolution"`
}

// ProductVulnerabilitySyncResult reports the outcome of a full-replace product vulnerability
// sync. Fields are pointers because the downstream data source may omit or partially populate
// them; a nil field means the count was not reported, not that it was zero.
type ProductVulnerabilitySyncResult struct {
	InsertedRecords *int `json:"insertedRecords,omitempty"`
	UpdatedRecords  *int `json:"updatedRecords,omitempty"`
	DeletedRecords  *int `json:"deletedRecords,omitempty"`
}

// VulnerabilityMetaResponse is the response for GET /products/vulnerabilities/meta.
type VulnerabilityMetaResponse struct {
	Severities []ChoiceListItem `json:"severities"`
	// Products lists every distinct product name found in the vulnerability
	// data, each with its distinct versions, both sorted ascending. The values
	// are the exact strings the search filters match on, so any option is
	// guaranteed to be selectable. Always a JSON array, empty when the backing
	// data source has no such query.
	Products []VulnerabilityProductOption `json:"products"`
}

// VulnerabilityProductOption is one product name with the distinct versions
// the vulnerability data carries for it.
type VulnerabilityProductOption struct {
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
}
