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

// --- instances / metrics ---

// InstanceSearchFilters holds the optional filter criteria for
// POST /instances/search. ProjectIDs, DeploymentIDs, and DeployedProductIDs
// are mutually exclusive — at most one may be non-empty.
type InstanceSearchFilters struct {
	StartDate          *string  `json:"startDate,omitempty"`
	EndDate            *string  `json:"endDate,omitempty"`
	ProjectIDs         []string `json:"projectIds,omitempty"`
	DeploymentIDs      []string `json:"deploymentIds,omitempty"`
	DeployedProductIDs []string `json:"deployedProductIds,omitempty"`
}

// SearchInstancesRequest is the request body for POST /instances/search.
// Unlike the other 4 instance endpoints, Filters (including its dates) is
// entirely optional.
type SearchInstancesRequest struct {
	Filters    *InstanceSearchFilters `json:"filters,omitempty"`
	Pagination Pagination             `json:"pagination"`
}

// InstanceMetadata is the metadata block embedded in an Instance.
type InstanceMetadata struct {
	ID                 string         `json:"id"`
	CoreCount          *int           `json:"coreCount"`
	Updates            *int           `json:"updates"`
	JDKVersion         *string        `json:"jdkVersion"`
	DeploymentMetadata map[string]any `json:"deploymentMetadata"`
	CreatedOn          string         `json:"createdOn"`
	UpdatedOn          string         `json:"updatedOn"`
	CustomCreatedOn    *string        `json:"customCreatedOn"`
	CustomUpdatedOn    *string        `json:"customUpdatedOn"`
}

// Instance is a single instance row.
type Instance struct {
	ID              string              `json:"id"`
	Key             string              `json:"key"`
	Project         *ReferenceTableItem `json:"project"`
	Deployment      *ReferenceTableItem `json:"deployment"`
	Product         *ReferenceTableItem `json:"product"`
	DeployedProduct *ReferenceTableItem `json:"deployedProduct"`
	CreatedOn       string              `json:"createdOn"`
	UpdatedOn       string              `json:"updatedOn"`
	Metadata        *InstanceMetadata   `json:"metadata"`
}

// SearchInstancesResponse is the response for POST /instances/search.
type SearchInstancesResponse struct {
	Instances []Instance `json:"instances"`
	Total     int        `json:"total"`
	Offset    int        `json:"offset"`
	Limit     int        `json:"limit"`
}

// InstanceDateRangeFilters is the shared filter shape for
// POST /instances/metrics/search and POST /instances/usages/search.
// StartDate/EndDate are required; ProjectIDs, DeploymentIDs, and
// DeployedProductIDs are mutually exclusive — at most one may be non-empty.
type InstanceDateRangeFilters struct {
	StartDate          string   `json:"startDate"`
	EndDate            string   `json:"endDate"`
	ProjectIDs         []string `json:"projectIds,omitempty"`
	DeploymentIDs      []string `json:"deploymentIds,omitempty"`
	DeployedProductIDs []string `json:"deployedProductIds,omitempty"`
}

// InstanceMetricsRequest is the request body for POST /instances/metrics/search.
type InstanceMetricsRequest struct {
	Filters InstanceDateRangeFilters `json:"filters"`
}

// InstanceDataPoint is a single metric snapshot for an instance.
type InstanceDataPoint struct {
	Date               string         `json:"date"`
	CreatedOn          string         `json:"createdOn"`
	CoreCount          *int           `json:"coreCount"`
	JDKVersion         *string        `json:"jdkVersion"`
	Updates            *int           `json:"updates"`
	DeploymentMetadata map[string]any `json:"deploymentMetadata"`
}

// InstanceMetric is one instance's metric time series, ordered newest to oldest.
type InstanceMetric struct {
	InstanceID      string              `json:"instanceId"`
	InstanceKey     string              `json:"instanceKey"`
	Project         *ReferenceTableItem `json:"project"`
	Deployment      *ReferenceTableItem `json:"deployment"`
	Product         *ReferenceTableItem `json:"product"`
	DeployedProduct *ReferenceTableItem `json:"deployedProduct"`
	DataPoints      []InstanceDataPoint `json:"dataPoints"`
}

// InstanceMetricsResponse is the response for POST /instances/metrics/search.
type InstanceMetricsResponse struct {
	Metrics        []InstanceMetric `json:"metrics"`
	TotalInstances int              `json:"totalInstances"`
	StartDate      string           `json:"startDate"`
	EndDate        string           `json:"endDate"`
}

// InstanceUsageRequest is the request body for POST /instances/usages/search.
type InstanceUsageRequest struct {
	Filters InstanceDateRangeFilters `json:"filters"`
}

// InstanceSummary is one period's usage counts for an instance, keyed by an
// open set of count-type names (e.g. "TOTAL_USERS", "TRANSACTION_COUNT").
type InstanceSummary struct {
	Period string         `json:"period"`
	Counts map[string]int `json:"counts"`
}

// InstanceUsageEntry is one instance's usage time series.
type InstanceUsageEntry struct {
	InstanceID      string              `json:"instanceId"`
	InstanceKey     string              `json:"instanceKey"`
	Project         *ReferenceTableItem `json:"project"`
	Deployment      *ReferenceTableItem `json:"deployment"`
	Product         *ReferenceTableItem `json:"product"`
	DeployedProduct *ReferenceTableItem `json:"deployedProduct"`
	PeriodSummaries []InstanceSummary   `json:"periodSummaries"`
}

// InstanceUsageResponse is the response for POST /instances/usages/search.
type InstanceUsageResponse struct {
	Usages         []InstanceUsageEntry `json:"usages"`
	TotalInstances int                  `json:"totalInstances"`
	StartDate      string               `json:"startDate"`
	EndDate        string               `json:"endDate"`
}

// InstanceStatsFilters extends InstanceDateRangeFilters with an optional
// dataSource discriminator, used by the two .../stats/search endpoints only.
type InstanceStatsFilters struct {
	InstanceDateRangeFilters
	// DataSource filters by how the data point was recorded: 1 = API Call, 2 = File Upload.
	DataSource *int `json:"dataSource,omitempty"`
}

// InstanceMetricsStatsRequest is the request body for POST /instances/metrics/stats/search.
type InstanceMetricsStatsRequest struct {
	Filters InstanceStatsFilters `json:"filters"`
}

// InstanceMetricSummary is the current/min/max/avg summary for a
// metrics-stats query.
type InstanceMetricSummary struct {
	Current float64 `json:"current"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Avg     float64 `json:"avg"`
}

// InstanceMetricsStatsResponse is the response for
// POST /instances/metrics/stats/search. Stats is keyed by date, then by
// metric name (e.g. "TOTAL_CORES") — an open set defined by ServiceNow, not
// a fixed enum.
type InstanceMetricsStatsResponse struct {
	Stats     map[string]map[string]int `json:"stats"`
	Summary   InstanceMetricSummary     `json:"summary"`
	Total     int                       `json:"total"`
	StartDate string                    `json:"startDate"`
	EndDate   string                    `json:"endDate"`
}

// InstanceUsageStatsRequest is the request body for POST /instances/usages/stats/search.
type InstanceUsageStatsRequest struct {
	Filters InstanceStatsFilters `json:"filters"`
}

// InstanceUsageStatsResponse is the response for POST /instances/usages/stats/search.
// Stats is keyed by date, then by metric name, same rationale as
// InstanceMetricsStatsResponse.Stats.
type InstanceUsageStatsResponse struct {
	Stats     map[string]map[string]int `json:"stats"`
	Total     int                       `json:"total"`
	StartDate string                    `json:"startDate"`
	EndDate   string                    `json:"endDate"`
}
