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

/**
 * Types mirroring `apps/csm-portal/backend/openapi.yaml`. The CSM portal
 * backend proxies these calls to the entity service. Keep this file in sync
 * with the OpenAPI spec: every endpoint hook below imports its request /
 * response from here. Types are prefixed `Be` to distinguish them from
 * existing UI-shape types (`Case`, `Project`, etc.) without namespace imports.
 */

export * from "./types/shared";
export * from "./types/savedFilterViews";
export * from "./types/cases";
export * from "./types/caseCreate";
export * from "./types/serviceCatalogs";
export * from "./types/caseUpdates";
export * from "./types/caseSearch";
export * from "./types/escalations";
export * from "./types/comments";
export * from "./types/caseUpdateRequests";
export * from "./types/conversations";
export * from "./types/activities";
export * from "./types/attachments";
export * from "./types/users";
export * from "./types/accounts";
export * from "./types/projects";
export * from "./types/deployments";
export * from "./types/products";
export * from "./types/deployedProducts";
export * from "./types/callRequests";
export * from "./types/githubIssues";
export * from "./types/tasks";
export * from "./types/changeRequests";
export * from "./types/changeRequestPayloads";
export * from "./types/directory";
export * from "./types/serviceReferences";
export * from "./types/incidents";
export * from "./types/sreAlerts";
export * from "./types/alerts";
export * from "./types/problems";
export * from "./types/incidentTasks";
export * from "./types/vulnerabilities";
export * from "./types/timeCards";
export * from "./types/dashboards";
export * from "./types/caseFeedback";
export * from "./types/reports";
export * from "./types/outages";
export * from "./types/specialistHandoffs";
export * from "./types/standardChanges";
export * from "./types/auditLog";
export * from "./types/internalProjects";
