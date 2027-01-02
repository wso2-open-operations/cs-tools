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

// routePoliciesPlg declares the policy of the PLG routes registered by registerPLGRoutes.
var routePoliciesPlg = routePolicyTable{
	"GET /plg/analytics/dashboard":                                                  {Policy: PolicyInternal},
	"POST /plg/analytics/dashboard/registrations":                                   {Policy: PolicyInternal},
	"POST /plg/analytics/eligible-corporate-registrations":                          {Policy: PolicyService},
	"POST /plg/ingest-failures":                                                     {Policy: PolicyService},
	"GET /plg/lifecycle":                                                            {Policy: PolicyInternal},
	"PATCH /plg/notes/{noteId}":                                                     {Policy: PolicyInternal},
	"POST /plg/organizations/aggregate":                                             {Policy: PolicyInternal},
	"POST /plg/organizations/identities":                                            {Policy: PolicyInternal},
	"POST /plg/organizations/search":                                                {Policy: PolicyInternal},
	"GET /plg/organizations/{organizationId}":                                       {Policy: PolicyInternal},
	"PATCH /plg/organizations/{organizationId}":                                     {Policy: PolicyInternal},
	"GET /plg/organizations/{organizationId}/products/{productCode}":                {Policy: PolicyInternal},
	"PATCH /plg/organizations/{organizationId}/products/{productCode}":              {Policy: PolicyInternal},
	"POST /plg/organizations/{organizationId}/products/{productCode}/notes":         {Policy: PolicyInternal},
	"POST /plg/organizations/{organizationId}/products/{productCode}/playbook-runs": {Policy: PolicyInternal},
	"GET /plg/pairings/{orgPlatformId}/location":                                    {Policy: PolicyInternal},
	"PUT /plg/pairings/{orgPlatformId}/registration-validation":                     {Policy: PolicyService},
	"PATCH /plg/playbook-run-tasks/{taskId}":                                        {Policy: PolicyInternal},
	"GET /plg/playbook-run-tasks/{taskId}/shape":                                    {Policy: PolicyInternal},
	"DELETE /plg/playbook-runs/{playbookRunId}":                                     {Policy: PolicyInternal},
	"GET /plg/playbooks":                                                            {Policy: PolicyInternal},
	"DELETE /plg/playbooks/{playbookId}":                                            {Policy: PolicyInternal},
	"GET /plg/playbooks/{playbookId}":                                               {Policy: PolicyInternal},
	"PATCH /plg/playbooks/{playbookId}":                                             {Policy: PolicyInternal},
	"PUT /plg/playbooks/{playbookId}/tasks":                                         {Policy: PolicyInternal},
	"GET /plg/products":                                                             {Policy: PolicyInternal},
	"POST /plg/products/{productCode}/playbooks":                                    {Policy: PolicyInternal},
	"POST /plg/registrations/aggregate":                                             {Policy: PolicyInternal},
	"POST /plg/registrations/ingest":                                                {Policy: PolicyService},
	"POST /plg/registrations/search":                                                {Policy: PolicyInternal},
	"POST /plg/registrations/validation-queue":                                      {Policy: PolicyService},
	"POST /plg/registrations/volume-trend":                                          {Policy: PolicyInternal},
	"POST /plg/registrations/{orgPlatformId}/acknowledge":                           {Policy: PolicyInternal},
	"POST /plg/users/search":                                                        {Policy: PolicyInternal},
	"POST /plg/work-queue/search":                                                   {Policy: PolicyInternal},
}
