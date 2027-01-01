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

// routePoliciesOperations declares the policy of incidents, problems, outages, alerts, change requests, announcements and SLA administration.
var routePoliciesOperations = routePolicyTable{
	"POST /acp/reopen-check":                        {Policy: PolicyService},
	"POST /alert-incident-mappings":                 {Policy: PolicyUnclassified},
	"POST /alert-incident-mappings/lookup":          {Policy: PolicyUnclassified},
	"POST /announcement-requests":                   {Policy: PolicyInternal},
	"POST /announcement-requests/search":            {Policy: PolicyInternal},
	"GET /announcement-requests/{id}":               {Policy: PolicyInternal},
	"PATCH /announcement-requests/{id}":             {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/approve":      {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/auto-publish": {Policy: PolicyInternal},
	"GET /announcement-requests/{id}/deliveries":    {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/deliveries":   {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/dry-run":      {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/publish":      {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/schedule":     {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/submit":       {Policy: PolicyInternal},
	"GET /announcement-requests/{id}/updates":       {Policy: PolicyInternal},
	"POST /announcement-requests/{id}/updates":      {Policy: PolicyInternal},
	"POST /announcements/registry/cases":            {Policy: PolicyInternal},
	"POST /announcements/registry/rows":             {Policy: PolicyInternal},
	"POST /autoclosure/candidates":                  {Policy: PolicyInternal},
	"POST /autoclosure/cases/{id}/advance":          {Policy: PolicyInternal},
	"POST /change-requests":                         {Policy: PolicyInternal},
	"POST /change-requests/aggregate":               {Policy: PolicyScoped, Note: "repository.Scoped: changeRequestRepo"},
	"POST /change-requests/link-options":            {Policy: PolicyInternal},
	"POST /change-requests/search":                  {Policy: PolicyScoped, Note: "repository.Scoped: changeRequestRepo"},
	"GET /change-requests/{id}":                     {Policy: PolicyScoped, Note: "repository.Scoped: changeRequestRepo; the change request is read as the caller first, then the customer's proposed time is added under the system identity"},
	"PATCH /change-requests/{id}":                   {Policy: PolicyScoped, Note: "repository.Scoped: changeRequestRepo; the change request is written and read back as the caller, then the customer's proposed time is added to the response under the system identity"},
	"GET /change-requests/{id}/approvals":           {Policy: PolicyScoped, Note: "repository.Scoped: changeRequestRepo"},
	"POST /change-requests/{id}/approvals/decision": {Policy: PolicyUnclassified},
	"GET /cloud-status/availabilities":              {Policy: PolicyUnclassified},
	"GET /cloud-status/availability-history":        {Policy: PolicyUnclassified},
	"GET /cloud-status/incidents":                   {Policy: PolicyUnclassified},
	"GET /cloud-status/incidents/{id}":              {Policy: PolicyUnclassified},
	"GET /cloud-status/monitors":                    {Policy: PolicyUnclassified},
	"POST /incident-tasks/aggregate":                {Policy: PolicyInternal},
	"POST /incident-tasks/search":                   {Policy: PolicyInternal},
	"GET /incident-tasks/{id}":                      {Policy: PolicyInternal},
	"PATCH /incident-tasks/{id}":                    {Policy: PolicyInternal},
	"POST /incidents":                               {Policy: PolicyInternal},
	"POST /incidents/aggregate":                     {Policy: PolicyInternal},
	"GET /incidents/create-defaults":                {Policy: PolicyInternal},
	"POST /incidents/search":                        {Policy: PolicyInternal},
	"GET /incidents/{id}":                           {Policy: PolicyInternal},
	"PATCH /incidents/{id}":                         {Policy: PolicyInternal},
	"POST /incidents/{id}/activities/search":        {Policy: PolicyInternal},
	"POST /incidents/{id}/specialist-handoffs":      {Policy: PolicyInternal},
	"POST /internal/availability/sweep":             {Policy: PolicyInternal},
	"GET /internal/cloud-status/pending":            {Policy: PolicyUnclassified},
	"POST /internal/cloud-status/sweep":             {Policy: PolicyUnclassified},
	"POST /internal/cloud-status/{id}/claim":        {Policy: PolicyUnclassified},
	"POST /internal/cloud-status/{id}/delivery":     {Policy: PolicyUnclassified},
	"POST /outage-communications/sweep":             {Policy: PolicyServiceChecked, Note: "outageCommunicationService.requireInternalCaller in outageCommunicationService.Sweep"},
	"POST /outage-notifications/sweep":              {Policy: PolicyServiceChecked, Note: "outageNotificationService.requireInternalCaller in outageNotificationService.Sweep"},
	"POST /outages":                                 {Policy: PolicyUnclassified},
	"GET /outages/metadata":                         {Policy: PolicyUnclassified},
	"POST /outages/search":                          {Policy: PolicyUnclassified},
	"GET /outages/{id}":                             {Policy: PolicyUnclassified},
	"PATCH /outages/{id}":                           {Policy: PolicyUnclassified},
	"POST /outages/{id}/communications":             {Policy: PolicyUnclassified},
	"POST /outages/{id}/communications/search":      {Policy: PolicyUnclassified},
	"GET /outages/{id}/notification-state":          {Policy: PolicyServiceChecked, Note: "outageNotificationService.requireInternalCaller in outageNotificationService.State"},
	"GET /outages/{number}/communication-log":       {Policy: PolicyServiceChecked, Note: "outageCommunicationService.requireInternalCaller in outageCommunicationService.Log"},
	"POST /problems":                                {Policy: PolicyInternal},
	"POST /problems/aggregate":                      {Policy: PolicyInternal},
	"POST /problems/search":                         {Policy: PolicyInternal},
	"GET /problems/{id}":                            {Policy: PolicyInternal},
	"PATCH /problems/{id}":                          {Policy: PolicyInternal},
	"GET /runbooks":                                 {Policy: PolicyInternal},
	"POST /runbooks":                                {Policy: PolicyInternal},
	"POST /runbooks/import":                         {Policy: PolicyInternal},
	"DELETE /runbooks/{id}":                         {Policy: PolicyInternal},
	"PUT /runbooks/{id}":                            {Policy: PolicyInternal},
	"GET /sla-duration-policy":                      {Policy: PolicyServiceChecked, Note: "RequireInternalCaller in slaDurationPolicyService.ListSLADurationPolicy"},
	"POST /sla-engine/recalculate":                  {Policy: PolicyServiceChecked, Note: "slaStatusService.requireCSMPortalBackendCaller in slaStatusService.RequestRecalculation"},
	"GET /sla-status":                               {Policy: PolicyUnclassified},
	"GET /sla-status/clock-state":                   {Policy: PolicyServiceChecked, Note: "slaStatusService.requireInternalCaller in slaStatusService.GetClockState"},
	"POST /slas/search":                             {Policy: PolicyInternal},
	"GET /slas/{id}":                                {Policy: PolicyInternal},
}
