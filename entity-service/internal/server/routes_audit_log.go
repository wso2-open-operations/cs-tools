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

import (
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// registerAuditLogRoutes registers the audit log maintenance and admin routes.
func registerAuditLogRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db        = d.db
		cfg       = d.cfg
		accessSvc = d.accessSvc
	)

	// The audit log's upkeep (migration 0295), called by csm-scheduled-tasks, weekly by default.
	// Off unless CSM_AUDIT_LOG_ENABLED=true: it needs the migration applied and
	// EXECUTE on the audit_* functions for the application's database role.
	if db != nil && cfg.AuditLogEnabled {
		auditLogMaintenanceHandler := handler.NewAuditLogMaintenanceHandler(
			service.NewAuditLogMaintenanceService(repository.NewAuditLogRepository(repository.NewScoped(db)), cfg.AuditLogMonthsAhead, cfg.AuditLogRetentionMonths))
		mux.HandleFunc("POST /audit-log/maintenance", serviceOnly(accessSvc, auditLogMaintenanceHandler.Run))

		// The CSM portal's audit log screen (migrations 0318, 0320): read the log, and ask
		// for changes to which tables are audited. The service accepts only csm-portal-backend acting for a
		// signed-in internal person, after its own admin check.
		auditLogAdminHandler := handler.NewAuditLogAdminHandler(service.NewAuditLogAdminService(
			repository.NewAuditLogAdminRepository(repository.NewScoped(db)),
			repository.NewCaseEscalationAccessRepository(db), accessSvc, cfg.CSMPortalBackendClientID))
		mux.HandleFunc("POST /audit-log/search", auditLogAdminHandler.Search)
		mux.HandleFunc("GET /audit-log/tables", auditLogAdminHandler.ListTables)
		mux.HandleFunc("GET /audit-log/tables/{table}/columns", auditLogAdminHandler.ListColumns)
		// What is audited changes only through a request that a second admin approves.
		mux.HandleFunc("POST /audit-log/requests", auditLogAdminHandler.CreateRequest)
		mux.HandleFunc("GET /audit-log/requests", auditLogAdminHandler.ListRequests)
		mux.HandleFunc("POST /audit-log/requests/{id}/approve", auditLogAdminHandler.Approve)
		mux.HandleFunc("POST /audit-log/requests/{id}/reject", auditLogAdminHandler.Reject)
		mux.HandleFunc("POST /audit-log/requests/{id}/cancel", auditLogAdminHandler.Cancel)
	}
}
