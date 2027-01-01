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

// routePoliciesCases declares the policy of cases and the records attached to them: comments, conversations, call requests, escalations, attachments, tags, tasks, time cards.
var routePoliciesCases = routePolicyTable{
	"PUT /action-items/{id}":                               {Policy: PolicyInternal},
	"GET /action-items/{id}/comments":                      {Policy: PolicyInternal},
	"POST /action-items/{id}/comments":                     {Policy: PolicyInternal},
	"PUT /action-items/{id}/status":                        {Policy: PolicyInternal},
	"POST /attachments/delete":                             {Policy: PolicyScoped, Note: "repository.Scoped: storedAttachmentRepo; the attachment and its parent are read as the caller first, then it is marked deleted under the system identity"},
	"GET /attachments/inline/{id}/location":                {Policy: PolicyScoped, Note: "repository.Scoped: storedAttachmentRepo"},
	"POST /attachments/inline/{id}/relocated":              {Policy: PolicyScoped, Note: "repository.Scoped: storedAttachmentRepo; the image is read as the caller first, then its storage key is updated under the system identity"},
	"POST /attachments/locate":                             {Policy: PolicyScoped, Note: "repository.Scoped: storedAttachmentRepo"},
	"POST /attachments/search":                             {Policy: PolicyScoped, Note: "repository.Scoped: caseRepo"},
	"POST /attachments/upload":                             {Policy: PolicyScoped, Note: "repository.Scoped: storedAttachmentRepo"},
	"POST /attachments/upload/{id}/authorize":              {Policy: PolicyScoped, Note: "repository.Scoped: storedAttachmentRepo"},
	"POST /attachments/upload/{id}/confirm":                {Policy: PolicyUnclassified},
	"POST /attachments/uploads/cleanup":                    {Policy: PolicyServiceChecked, Note: "RequireInternalCaller in attachmentUploadCleanupService.CleanupUploads"},
	"POST /attachments/uploads/cleanup/acknowledge":        {Policy: PolicyServiceChecked, Note: "RequireInternalCaller in attachmentUploadCleanupService.AcknowledgeOrphans"},
	"POST /call-requests":                                  {Policy: PolicyUnclassified},
	"POST /call-requests/search":                           {Policy: PolicyScoped, Note: "repository.Scoped: callRequestRepo"},
	"POST /call-requests/search-all":                       {Policy: PolicyScoped, Note: "repository.Scoped: callRequestRepo"},
	"PATCH /call-requests/{id}":                            {Policy: PolicyUnclassified},
	"GET /case-escalation-access/deescalators":             {Policy: PolicyServiceChecked, Note: "caseEscalationAccessService.requireCSMPortalBackendCaller in caseEscalationAccessService.ListDeescalators"},
	"DELETE /case-escalation-access/deescalators/{userId}": {Policy: PolicyServiceChecked, Note: "caseEscalationAccessService.requireCSMPortalBackendCaller in caseEscalationAccessService.RevokeDeescalator"},
	"PUT /case-escalation-access/deescalators/{userId}":    {Policy: PolicyServiceChecked, Note: "caseEscalationAccessService.requireCSMPortalBackendCaller in caseEscalationAccessService.GrantDeescalator"},
	"POST /cases":                               {Policy: PolicyUnclassified},
	"POST /cases/aggregate":                     {Policy: PolicyScoped, Note: "repository.Scoped: caseRepo"},
	"POST /cases/feedback/aggregate":            {Policy: PolicyUnclassified},
	"POST /cases/feedback/search":               {Policy: PolicyUnclassified},
	"POST /cases/search":                        {Policy: PolicyScoped, Note: "repository.Scoped: caseRepo"},
	"POST /cases/time-cards/search":             {Policy: PolicyScoped, Note: "repository.Scoped: timeCardRepo"},
	"POST /cases/volume-trend":                  {Policy: PolicyServiceChecked, Note: "RequireInternalCaller in caseService.CaseVolumeTrend"},
	"POST /cases/{caseId}/github-issue-records": {Policy: PolicyServiceChecked, Note: "RequireInternalCaller in caseGitIssueRecordService.Record"},
	"GET /cases/{id}":                           {Policy: PolicyScoped, Note: "repository.Scoped: caseRepo"},
	"PATCH /cases/{id}":                         {Policy: PolicyUnclassified},
	"POST /cases/{id}/activities/search":        {Policy: PolicyScoped, Note: "repository.Scoped: caseRepo"},
	"POST /cases/{id}/comments":                 {Policy: PolicyUnclassified},
	"POST /cases/{id}/comments/search":          {Policy: PolicyScoped, Note: "repository.Scoped: caseRepo"},
	"GET /cases/{id}/escalations":               {Policy: PolicyUnclassified},
	"POST /cases/{id}/escalations":              {Policy: PolicyUnclassified},
	"GET /cases/{id}/feedback":                  {Policy: PolicyServiceChecked, Note: "caseService.requireInternalCaller in caseService.GetCaseFeedback"},
	"POST /cases/{id}/feedback":                 {Policy: PolicyUnclassified},
	"POST /cases/{id}/github-issues":            {Policy: PolicyUnclassified},
	"DELETE /cases/{id}/log-collection":         {Policy: PolicyServiceChecked, Note: "logCollectionService.requireCSMPortalUser in logCollectionService.Purge"},
	"POST /cases/{id}/log-collection":           {Policy: PolicyServiceChecked, Note: "logCollectionService.requireCSMPortalUser in logCollectionService.Start"},
	"POST /cases/{id}/sla/recalculate":          {Policy: PolicyServiceChecked, Note: "caseSLARecalcService.requireCSMPortalBackendCaller in caseSLARecalcService.RecalculateCasePauseTotals"},
	"POST /cases/{id}/tags":                     {Policy: PolicyUnclassified},
	"DELETE /cases/{id}/tags/{tagId}":           {Policy: PolicyServiceChecked, Note: "caseService.requireInternalCaseCaller in caseService.RemoveCaseTag"},
	"POST /cases/{id}/tasks":                    {Policy: PolicyUnclassified},
	"POST /cases/{id}/tasks/search":             {Policy: PolicyUnclassified},
	"POST /comments":                            {Policy: PolicyUnclassified},
	"POST /comments/search":                     {Policy: PolicyUnclassified},
	"DELETE /comments/{id}":                     {Policy: PolicyInternal},
	"GET /comments/{id}":                        {Policy: PolicyInternal},
	"PATCH /comments/{id}":                      {Policy: PolicyInternal},
	"GET /comments/{id}/history":                {Policy: PolicyInternal},
	"POST /conversations":                       {Policy: PolicyScoped, Note: "repository.Scoped: conversationRepo"},
	"POST /conversations/search":                {Policy: PolicyScoped, Note: "repository.Scoped: conversationRepo"},
	"GET /conversations/{id}":                   {Policy: PolicyScoped, Note: "repository.Scoped: conversationRepo"},
	"PATCH /conversations/{id}":                 {Policy: PolicyScoped, Note: "repository.Scoped: conversationRepo"},
	"POST /escalations":                         {Policy: PolicyUnclassified},
	"POST /escalations/search":                  {Policy: PolicyScoped, Note: "repository.Scoped: escalationRepo"},
	"POST /pending-verifications":               {Policy: PolicyScoped, Note: "repository.Scoped: pendingVerificationRepo"},
	"POST /pending-verifications/search":        {Policy: PolicyScoped, Note: "repository.Scoped: pendingVerificationRepo"},
	"PATCH /pending-verifications/{id}":         {Policy: PolicyScoped, Note: "repository.Scoped: pendingVerificationRepo"},
	"GET /risks/{id}/action-items":              {Policy: PolicyInternal},
	"POST /risks/{id}/action-items":             {Policy: PolicyInternal},
	"PUT /risks/{id}/close":                     {Policy: PolicyInternal},
	"GET /tags/search":                          {Policy: PolicyUnclassified},
	"POST /tags/search":                         {Policy: PolicyUnclassified},
	"POST /tasks/search":                        {Policy: PolicyUnclassified},
	"GET /tasks/{id}":                           {Policy: PolicyUnclassified},
	"PATCH /tasks/{id}":                         {Policy: PolicyUnclassified},
	"POST /time-cards":                          {Policy: PolicyInternal},
	"POST /time-cards/aggregate":                {Policy: PolicyScoped, Note: "repository.Scoped: timeCardRepo"},
	"POST /time-cards/search":                   {Policy: PolicyScoped, Note: "repository.Scoped: timeCardRepo"},
	"DELETE /time-cards/{id}":                   {Policy: PolicyInternal},
	"PATCH /time-cards/{id}":                    {Policy: PolicyInternal},
}
