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

// routePoliciesProducts declares the policy of the product catalogue, knowledge base, cloud requests and source-control integration.
var routePoliciesProducts = routePolicyTable{
	"GET /carbon-kernel-releases":                                              {Policy: PolicyServiceChecked, Note: "productCatalogService.requireReader in productCatalogService.ListCarbonKernelReleases"},
	"GET /carbon-platform-history":                                             {Policy: PolicyServiceChecked, Note: "productCatalogService.requireReader in productCatalogService.ListCarbonPlatformHistory"},
	"POST /configuration-items/search":                                         {Policy: PolicyUnclassified},
	"POST /github/deliveries":                                                  {Policy: PolicyServiceChecked, Note: "the handler requires a client id in the configured machine clients (GithubDeliveryHandler.Handle)"},
	"POST /github/service-requests":                                            {Policy: PolicyServiceChecked, Note: "the handler requires a client id in the configured machine clients (GithubServiceRequestHandler.Create)"},
	"PUT /github/service-requests/{owner}/{repository}/{issueNumber}/severity": {Policy: PolicyServiceChecked, Note: "the handler requires a client id in the configured machine clients (GithubServiceRequestHandler.SetSeverity)"},
	"POST /kb-articles":                                                        {Policy: PolicyUnclassified},
	"POST /kb-articles/search":                                                 {Policy: PolicyUnclassified},
	"DELETE /kb-articles/{id}":                                                 {Policy: PolicyUnclassified},
	"GET /kb-articles/{id}":                                                    {Policy: PolicyUnclassified},
	"PATCH /kb-articles/{id}":                                                  {Policy: PolicyUnclassified},
	"GET /kb-articles/{id}/history":                                            {Policy: PolicyUnclassified},
	"PATCH /kb-articles/{id}/state":                                            {Policy: PolicyUnclassified},
	"DELETE /kb-manager-groups":                                                {Policy: PolicyUnclassified},
	"POST /kb-manager-groups":                                                  {Policy: PolicyUnclassified},
	"POST /kb-manager-groups/search":                                           {Policy: PolicyUnclassified},
	"DELETE /kb-manager-users":                                                 {Policy: PolicyUnclassified},
	"POST /kb-manager-users":                                                   {Policy: PolicyUnclassified},
	"POST /kb-manager-users/search":                                            {Policy: PolicyUnclassified},
	"GET /knowledge-bases":                                                     {Policy: PolicyUnclassified},
	"POST /knowledge-bases":                                                    {Policy: PolicyUnclassified},
	"PATCH /knowledge-bases/{id}":                                              {Policy: PolicyUnclassified},
	"PATCH /knowledge-bases/{id}/active":                                       {Policy: PolicyUnclassified},
	"POST /product-versions/search":                                            {Policy: PolicyServiceChecked, Note: "productCatalogService.requireReader in productCatalogService.SearchAllProductVersions"},
	"GET /product-versions/{id}":                                               {Policy: PolicyServiceChecked, Note: "productCatalogService.requireReader in productCatalogService.GetProductVersion"},
	"PATCH /product-versions/{id}":                                             {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.write"},
	"POST /product-versions/{id}/retire":                                       {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.write"},
	"POST /product-work-items/backfill":                                        {Policy: PolicyService},
	"GET /product-work-items/dashboard":                                        {Policy: PolicyInternal},
	"GET /product-work-items/lead-dashboard":                                   {Policy: PolicyInternal},
	"GET /product-work-items/lead-dashboard/items":                             {Policy: PolicyInternal},
	"GET /product-work-items/lead-dashboard/timeseries":                        {Policy: PolicyInternal},
	"POST /product-work-items/reconcile":                                       {Policy: PolicyService},
	"POST /product-work-items/search":                                          {Policy: PolicyInternal},
	"POST /product-work-items/sla-snapshots":                                   {Policy: PolicyService},
	"POST /product-work-items/webhook-redeliveries":                            {Policy: PolicyService},
	"GET /product-work-items/{id}":                                             {Policy: PolicyInternal},
	"POST /product-work-items/{id}/board-status":                               {Policy: PolicyInternal},
	"POST /product-work-items/{id}/close":                                      {Policy: PolicyInternal},
	"POST /product-work-items/{id}/commands/{commandId}/retry":                 {Policy: PolicyInternal},
	"POST /product-work-items/{id}/comments":                                   {Policy: PolicyInternal},
	"GET /product-work-items/{id}/content":                                     {Policy: PolicyInternal},
	"GET /product-work-items/{id}/github-assets":                               {Policy: PolicyInternal},
	"POST /products":                                                           {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.write"},
	"GET /products/github-repo":                                                {Policy: PolicyUnclassified},
	"POST /products/search":                                                    {Policy: PolicyUnclassified},
	"GET /products/vulnerabilities/meta":                                       {Policy: PolicyUnclassified},
	"POST /products/vulnerabilities/search":                                    {Policy: PolicyUnclassified},
	"POST /products/vulnerabilities/sync":                                      {Policy: PolicyServiceChecked, Note: "the handler requires a client id in the configured machine clients (ProductVulnerabilityHandler.SyncProductVulnerabilities)"},
	"GET /products/vulnerabilities/{id}":                                       {Policy: PolicyUnclassified},
	"GET /products/{id}":                                                       {Policy: PolicyServiceChecked, Note: "productCatalogService.requireReader in productCatalogService.GetProduct"},
	"PATCH /products/{id}":                                                     {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.write"},
	"POST /products/{id}/versions":                                             {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.CreateProductVersions"},
	"POST /products/{id}/versions/search":                                      {Policy: PolicyUnclassified},
	"GET /release-lines":                                                       {Policy: PolicyServiceChecked, Note: "productCatalogService.requireReader in productCatalogService.ListReleaseLines"},
	"POST /release-lines":                                                      {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.write"},
	"PATCH /release-lines/{id}":                                                {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.write"},
	"POST /release-lines/{id}/retire":                                          {Policy: PolicyServiceChecked, Note: "productCatalogService.requireEditor in productCatalogService.write"},
	"POST /service-offerings/search":                                           {Policy: PolicyUnclassified},
	"POST /services/search":                                                    {Policy: PolicyUnclassified},
	"GET /sme-git-issues/status":                                               {Policy: PolicyService},
	"POST /wso2-cloud-requests":                                                {Policy: PolicyInternal},
	"POST /wso2-cloud-requests/search":                                         {Policy: PolicyInternal},
	"DELETE /wso2-cloud-requests/{id}":                                         {Policy: PolicyInternal},
	"GET /wso2-cloud-requests/{id}":                                            {Policy: PolicyInternal},
	"POST /wso2-cloud-requests/{id}/billing-account":                           {Policy: PolicyInternal},
	"DELETE /wso2-cloud-requests/{id}/claim":                                   {Policy: PolicyInternal},
	"POST /wso2-cloud-requests/{id}/claim":                                     {Policy: PolicyInternal},
	"POST /wso2-cloud-requests/{id}/resolve":                                   {Policy: PolicyInternal},
	"GET /wso2-cloud-requests/{id}/salesforce-account":                         {Policy: PolicyInternal},
	"PUT /wso2-cloud-requests/{id}/salesforce-link":                            {Policy: PolicyInternal},
	"POST /wso2-cloud/monthly-active-users":                                    {Policy: PolicyService},
	"GET /wso2-cloud/organizations/{orgId}/monthly-active-users":               {Policy: PolicyInternal},
	"GET /wso2-cloud/organizations/{orgId}/salesforce":                         {Policy: PolicyInternal},
	"GET /wso2-cloud/salesforce-accounts/{accountId}":                          {Policy: PolicyInternal},
}
