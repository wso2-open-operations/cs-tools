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

// routePoliciesPlatform declares the policy of health, search, audit log, reports, scheduled tasks and other platform routes.
var routePoliciesPlatform = routePolicyTable{
	"POST /audit-log/maintenance":                 {Policy: PolicyService},
	"GET /audit-log/requests":                     {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.ListChangeRequests"},
	"POST /audit-log/requests":                    {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.CreateChangeRequest"},
	"POST /audit-log/requests/{id}/approve":       {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.decide"},
	"POST /audit-log/requests/{id}/cancel":        {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.decide"},
	"POST /audit-log/requests/{id}/reject":        {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.decide"},
	"POST /audit-log/search":                      {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.Search"},
	"GET /audit-log/tables":                       {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.ListTables"},
	"GET /audit-log/tables/{table}/columns":       {Policy: PolicyServiceChecked, Note: "auditLogAdminService.requireCSMPortalBackendCaller in auditLogAdminService.ListColumns"},
	"GET /banners":                                {Policy: PolicyUnclassified},
	"POST /event-publish-failures":                {Policy: PolicyUnclassified},
	"POST /event-publish-failures/search":         {Policy: PolicyUnclassified},
	"POST /event-publish-failures/{id}/resolve":   {Policy: PolicyUnclassified},
	"GET /health":                                 {Policy: PolicyPublic, Note: "liveness probe with no credential; registered on the main router and on the separate health listener (NewHealthServer)"},
	"GET /health/database":                        {Policy: PolicyPublic, Note: "database probe with no credential; registered only on the separate health listener (NewHealthServer)"},
	"GET /metadata":                               {Policy: PolicyUnclassified},
	"GET /portal-banners":                         {Policy: PolicyServiceChecked, Note: "RequireInternalCaller in portalBannerService.ListCSM"},
	"POST /portal-banners":                        {Policy: PolicyServiceChecked, Note: "portalBannerService.requireCSMPortalBackendCaller in portalBannerService.Create"},
	"GET /portal-banners/manage":                  {Policy: PolicyServiceChecked, Note: "portalBannerService.requireCSMPortalBackendCaller in portalBannerService.ListAdmin"},
	"PUT /portal-banners/{id}":                    {Policy: PolicyServiceChecked, Note: "portalBannerService.requireCSMPortalBackendCaller in portalBannerService.Update"},
	"POST /query-hours/recompute":                 {Policy: PolicyInternal},
	"GET /reports/deprecated-product-usage":       {Policy: PolicyInternal},
	"GET /reports/eol-product-usage":              {Policy: PolicyInternal},
	"GET /reports/long-open-cases":                {Policy: PolicyInternal},
	"GET /reports/migration-cases":                {Policy: PolicyInternal},
	"GET /reports/mttr":                           {Policy: PolicyInternal},
	"GET /reports/product-discussions":            {Policy: PolicyInternal},
	"GET /reports/product-discussions/recipients": {Policy: PolicyInternal},
	"GET /reports/product-regressions":            {Policy: PolicyInternal},
	"GET /reports/query-hours":                    {Policy: PolicyInternal},
	"GET /reports/sla-breaches":                   {Policy: PolicyInternal},
	"GET /reports/worklogs":                       {Policy: PolicyInternal},
	"DELETE /scheduled-tasks/attempts":            {Policy: PolicyUnclassified},
	"GET /scheduled-tasks/attempts":               {Policy: PolicyUnclassified},
	"POST /scheduled-tasks/attempts":              {Policy: PolicyUnclassified},
	"PATCH /scheduled-tasks/attempts/{id}":        {Policy: PolicyUnclassified},
	"POST /search":                                {Policy: PolicyUnclassified},
}
