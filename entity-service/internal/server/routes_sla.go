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
)

// registerSLARoutes registers the SLA status, recalculation, duration policy,
// SLA record and SLA report routes.
func registerSLARoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc                = d.accessSvc
		slaStatusHandler         = d.slaStatusHandler
		slaDurationPolicyHandler = d.slaDurationPolicyHandler
		caseSLARecalcHandler     = d.caseSLARecalcHandler
		guardCaseID              = d.guardCaseID
		taskSlaHandler           = d.taskSlaHandler
		slaReportHandler         = d.slaReportHandler
	)

	if slaStatusHandler != nil {
		mux.HandleFunc("GET /sla-status", slaStatusHandler.SearchActiveSLAStatuses)
		mux.HandleFunc("GET /sla-status/clock-state", slaStatusHandler.GetClockState)
		mux.HandleFunc("POST /sla-engine/recalculate", slaStatusHandler.RequestRecalculation)
	}
	if caseSLARecalcHandler != nil {
		mux.HandleFunc("POST /cases/{id}/sla/recalculate", guardCaseID(caseSLARecalcHandler.RecalculatePauseTotals))
	}
	if slaDurationPolicyHandler != nil {
		mux.HandleFunc("GET /sla-duration-policy", slaDurationPolicyHandler.ListSLADurationPolicy)
	}

	mux.HandleFunc("GET /slas/{id}", internalOnly(accessSvc, taskSlaHandler.GetTaskSla))
	mux.HandleFunc("POST /slas/search", internalOnly(accessSvc, taskSlaHandler.SearchTaskSlas))
	mux.HandleFunc("GET /projects/{id}/slas/report", internalOnly(accessSvc, slaReportHandler.GetProjectSlaReport))
}
