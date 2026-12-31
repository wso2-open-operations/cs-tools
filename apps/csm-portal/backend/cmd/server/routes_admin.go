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

package main

import (
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// registerCaseEscalationAccessRoutes registers the admin routes that name who may
// de-escalate a case.
func registerCaseEscalationAccessRoutes(route routeFunc, caseEscalationAccessHandler *handler.CaseEscalationAccessHandler) {
	// Admin-only: who may de-escalate any case besides the leads of the case's
	// own ABT team (Admin > Escalation access). entity-service checks the
	// caller's admin role again from their token.
	route("GET /case-escalation-access/deescalators", handler.PermAdmin, caseEscalationAccessHandler.ListDeescalators)
	route("PUT /case-escalation-access/deescalators/{userId}", handler.PermAdmin, caseEscalationAccessHandler.PutDeescalator)
	route("DELETE /case-escalation-access/deescalators/{userId}", handler.PermAdmin, caseEscalationAccessHandler.DeleteDeescalator)
}

// registerAuditLogRoutes registers the audit log admin routes.
func registerAuditLogRoutes(route routeFunc, auditLogAdminHandler *handler.AuditLogAdminHandler) {
	// Admin-only: the audit log screen (Admin > Audit log): search the log, see which
	// tables are audited, and ask for a change to that (another admin approves it). entity-service accepts only this
	// backend's client id acting for the signed-in person.
	route("POST /audit-log/search", handler.PermAdmin, auditLogAdminHandler.Search)
	route("GET /audit-log/tables", handler.PermAdmin, auditLogAdminHandler.ListTables)
	route("GET /audit-log/tables/{table}/columns", handler.PermAdmin, auditLogAdminHandler.ListColumns)
	// What is audited changes only through a request that a second admin approves.
	route("POST /audit-log/requests", handler.PermAdmin, auditLogAdminHandler.CreateRequest)
	route("GET /audit-log/requests", handler.PermAdmin, auditLogAdminHandler.ListRequests)
	route("POST /audit-log/requests/{id}/approve", handler.PermAdmin, auditLogAdminHandler.Approve)
	route("POST /audit-log/requests/{id}/reject", handler.PermAdmin, auditLogAdminHandler.Reject)
	route("POST /audit-log/requests/{id}/cancel", handler.PermAdmin, auditLogAdminHandler.Cancel)
}

// registerBannerRoutes registers the portal banner routes.
func registerBannerRoutes(route routeFunc, bannerHandler *handler.BannerHandler) {
	route("GET /portal-banners", handler.PermView, bannerHandler.ListCSMBanners)
	route("GET /portal-banners/manage", handler.PermAdmin, bannerHandler.ListManagedBanners)
	route("POST /portal-banners", handler.PermAdmin, bannerHandler.CreateBanner)
	route("PUT /portal-banners/{id}", handler.PermAdmin, bannerHandler.UpdateBanner)
}

// registerApprovalRoutes registers the approval request routes.
func registerApprovalRoutes(route routeFunc, approvalHandler *handler.ApprovalRequestHandler) {
	// Approval requests: a banner or announcement needs an approver's sign-off
	// before it can go out. Reading is PermViewApprovals (every PermView holder
	// plus the approver role); deciding is PermApproveRequest (approver or admin;
	// entity-service refuses the requester deciding their own); asking for a
	// banner is admin-only, like every banner write; cancelling is any writer,
	// and entity-service holds it to the requester.
	route("GET /approval-requests", handler.PermViewApprovals, approvalHandler.ListApprovalRequests)
	route("POST /approval-requests", handler.PermAdmin, approvalHandler.CreateApprovalRequest)
	route("GET /approval-requests/{id}", handler.PermViewApprovals, approvalHandler.GetApprovalRequest)
	route("POST /approval-requests/{id}/approve", handler.PermApproveRequest, approvalHandler.ApproveApprovalRequest)
	route("POST /approval-requests/{id}/reject", handler.PermApproveRequest, approvalHandler.RejectApprovalRequest)
	route("POST /approval-requests/{id}/cancel", handler.PermWrite, approvalHandler.CancelApprovalRequest)
}
