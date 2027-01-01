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

// BusinessCriticality represents the criticality level of an IT service.
type BusinessCriticality string

const (
	BusinessCriticalityMostCritical     BusinessCriticality = "most_critical"
	BusinessCriticalitySomewhatCritical BusinessCriticality = "somewhat_critical"
	BusinessCriticalityLessCritical     BusinessCriticality = "less_critical"
	BusinessCriticalityNotCritical      BusinessCriticality = "not_critical"
)

// ServiceClassification represents the classification of an IT service.
type ServiceClassification string

const (
	ServiceClassificationBusinessService             ServiceClassification = "business_service"
	ServiceClassificationTechnologyManagementService ServiceClassification = "technology_management_service"
	ServiceClassificationApplicationService          ServiceClassification = "application_service"
)

// ITService is a single CMDB service entry returned in a search response.
type ITService struct {
	ID                    string                 `json:"id"`
	Name                  *string                `json:"name"`
	Class                 *string                `json:"class"`
	BusinessCriticality   *BusinessCriticality   `json:"businessCriticality"`
	ServiceClassification *ServiceClassification `json:"serviceClassification"`
	SupportGroup          *EntityRef             `json:"supportGroup"`
}

// ConfigurationItem is a single CMDB configuration item returned in a search response.
type ConfigurationItem struct {
	ID          string  `json:"id"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Class       *string `json:"class"`
}

// SearchConfigurationItemsFilters holds optional filter criteria for configuration item searches.
type SearchConfigurationItemsFilters struct {
	SearchQuery string `json:"searchQuery,omitempty"`
}

// SearchConfigurationItemsRequest is the input for POST /configuration-items/search.
type SearchConfigurationItemsRequest struct {
	Filters    *SearchConfigurationItemsFilters `json:"filters,omitempty"`
	Pagination Pagination                       `json:"pagination"`
}

// SearchConfigurationItemsResponse is the paginated result of a configuration items search.
type SearchConfigurationItemsResponse struct {
	ConfigurationItems []ConfigurationItem `json:"configurationItems"`
	Total              int                 `json:"total"`
	Offset             int                 `json:"offset"`
	Limit              int                 `json:"limit"`
}

// ServiceOfferingServiceRef is the parent service reference within a service offering.
type ServiceOfferingServiceRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ServiceOffering is a single service offering entry returned in a search response.
type ServiceOffering struct {
	ID      string                     `json:"id"`
	Name    string                     `json:"name"`
	Service *ServiceOfferingServiceRef `json:"service"`
}

// SearchServiceOfferingsFilters holds optional filter criteria for service offering searches.
type SearchServiceOfferingsFilters struct {
	ServiceIDs  []string `json:"serviceIds,omitempty"`
	SearchQuery string   `json:"searchQuery,omitempty"`
}

// SearchServiceOfferingsRequest is the input for POST /service-offerings/search.
type SearchServiceOfferingsRequest struct {
	Filters    *SearchServiceOfferingsFilters `json:"filters,omitempty"`
	Pagination Pagination                     `json:"pagination"`
}

// SearchServiceOfferingsResponse is the paginated result of a service offerings search.
type SearchServiceOfferingsResponse struct {
	ServiceOfferings []ServiceOffering `json:"serviceOfferings"`
	Total            int               `json:"total"`
	Offset           int               `json:"offset"`
	Limit            int               `json:"limit"`
}

// SearchITServicesFilters holds optional filter criteria for IT service searches.
//
// IDs narrows the result to the services with those ids (the way a caller that
// holds only an id, such as a filter restored from a URL, resolves it back to a
// name). It combines with SearchQuery (both must match). Omitted or empty means
// no id filter, the same as SearchDeploymentsRequest.IDs. Only applied on the
// Postgres data source; the other data source ignores it.
type SearchITServicesFilters struct {
	SearchQuery string   `json:"searchQuery,omitempty"`
	IDs         []string `json:"ids,omitempty"`
}

// SearchITServicesRequest is the input for POST /services/search.
type SearchITServicesRequest struct {
	Filters    *SearchITServicesFilters `json:"filters,omitempty"`
	Pagination Pagination               `json:"pagination"`
}

// SearchITServicesResponse is the paginated result of a services search.
type SearchITServicesResponse struct {
	Services []ITService `json:"services"`
	Total    int         `json:"total"`
	Offset   int         `json:"offset"`
	Limit    int         `json:"limit"`
}
